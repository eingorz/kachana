"use strict";

// Choosing a square of an image before it is sent. The server gets the original
// file and the numbers, and does the cropping itself. An input asks for it by
// data-crop with the sizes of the previews; the numbers go to the field "crop".

{
  const box = document.getElementById("cropper");
  const stage = box.querySelector(".crop-stage");
  const img = stage.querySelector("img");
  const zoom = box.querySelector("input[type=range]");
  const wholeRow = box.querySelector(".crop-whole");
  const whole = wholeRow.querySelector("input");
  const note = box.querySelector(".crop-webp");
  const shows = box.querySelector(".crop-shows");
  const use = box.querySelector("[data-crop-use]");
  const MAX = 8; // how many times closer than the largest square

  let input = null, used = false, previews = [];
  let W = 0, H = 0, x = 0, y = 0, side = 0; // the square, in pixels of the image

  const largest = () => Math.min(W, H);
  const smallest = () => Math.max(Math.min(largest(), 16), largest() / MAX);
  const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);

  // The size of the window on the screen and its distance from the edge.
  const pane = () => {
    const edge = parseFloat(getComputedStyle(stage).getPropertyValue("--edge-in"));
    return { edge, size: stage.clientWidth - 2 * edge };
  };

  // place puts an image so that the square at (x, y) fills size pixels at left and top.
  function place(el, size, edge) {
    const k = size / side;
    el.style.width = `${W * k}px`;
    el.style.height = `${H * k}px`;
    el.style.transform = `translate(${edge - x * k}px, ${edge - y * k}px)`;
  }

  function draw() {
    side = clamp(side, smallest(), largest());
    x = clamp(x, 0, W - side);
    y = clamp(y, 0, H - side);
    stage.classList.toggle("whole", whole.checked);
    zoom.disabled = whole.checked || smallest() === largest();
    zoom.value = smallest() === largest() ? 0 : 100 * Math.log(largest() / side) / Math.log(largest() / smallest());
    if (whole.checked) {
      const s = stage.clientWidth, k = s / Math.max(W, H);
      img.style.width = `${W * k}px`;
      img.style.height = `${H * k}px`;
      img.style.transform = `translate(${(s - W * k) / 2}px, ${(s - H * k) / 2}px)`;
    } else {
      const { edge, size } = pane();
      place(img, size, edge);
    }
    // A reaction is at most four times as wide as high, see .emote.
    for (const { size, el, pic } of previews) {
      el.style.height = `${size}px`;
      el.style.width = `${whole.checked ? size * Math.min(W / H, 4) : size}px`;
      if (whole.checked) {
        pic.style.width = "100%";
        pic.style.height = "100%";
        pic.style.transform = "";
      } else {
        place(pic, size, 0);
      }
    }
  }

  // zoomTo changes the square and keeps the point (u, v) of the window, from 0
  // to 1, over the same place of the image.
  function zoomTo(next, u = 0.5, v = 0.5) {
    next = clamp(next, smallest(), largest());
    x += (side - next) * u;
    y += (side - next) * v;
    side = next;
    draw();
  }

  const fingers = new Map();
  const within = (px, py) => {
    const r = stage.getBoundingClientRect(), { edge, size } = pane();
    return [(px - r.left - edge) / size, (py - r.top - edge) / size];
  };
  stage.addEventListener("pointerdown", (e) => {
    if (whole.checked || e.button > 0) return;
    stage.setPointerCapture(e.pointerId);
    fingers.set(e.pointerId, [e.clientX, e.clientY]);
  });
  stage.addEventListener("pointermove", (e) => {
    const was = fingers.get(e.pointerId);
    if (!was || whole.checked) return;
    const k = side / pane().size;
    if (fingers.size === 1) {
      x -= (e.clientX - was[0]) * k;
      y -= (e.clientY - was[1]) * k;
      fingers.set(e.pointerId, [e.clientX, e.clientY]);
      draw();
      return;
    }
    if (fingers.size !== 2) return;
    const measure = () => {
      const [a, b] = [...fingers.values()];
      return { d: Math.max(1, Math.hypot(a[0] - b[0], a[1] - b[1])), at: [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2] };
    };
    const before = measure();
    fingers.set(e.pointerId, [e.clientX, e.clientY]);
    const now = measure();
    x -= (now.at[0] - before.at[0]) * k;
    y -= (now.at[1] - before.at[1]) * k;
    zoomTo(side * before.d / now.d, ...within(...now.at));
  });
  for (const type of ["pointerup", "pointercancel"]) stage.addEventListener(type, (e) => fingers.delete(e.pointerId));

  // touch-action alone does not always stop the browser from zooming the page.
  for (const type of ["touchstart", "touchmove"]) stage.addEventListener(type, (e) => { if (e.cancelable) e.preventDefault(); }, { passive: false });

  stage.addEventListener("wheel", (e) => {
    e.preventDefault();
    if (whole.checked) return;
    const lines = e.deltaMode ? 16 : 1;
    zoomTo(side * Math.exp(clamp(e.deltaY * lines, -120, 120) * 0.002), ...within(e.clientX, e.clientY));
  }, { passive: false });

  stage.addEventListener("keydown", (e) => {
    if (whole.checked || e.ctrlKey || e.metaKey || e.altKey) return;
    const step = e.shiftKey ? 1 : side / 20;
    const move = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] }[e.key];
    if (move) {
      x += move[0];
      y += move[1];
      draw();
    } else if (e.key === "+" || e.key === "=") {
      zoomTo(side / 1.1);
    } else if (e.key === "-") {
      zoomTo(side * 1.1);
    } else {
      return;
    }
    e.preventDefault();
  });
  zoom.addEventListener("input", () => zoomTo(largest() * (smallest() / largest()) ** (zoom.value / 100)));
  whole.addEventListener("change", draw);
  addEventListener("resize", () => { if (box.open) draw(); });

  // An animation in WebP can only be used as it is, the server has no encoder.
  async function animatedWebP(file) {
    const b = new Uint8Array(await file.slice(0, 21).arrayBuffer());
    const text = (from) => String.fromCharCode(...b.slice(from, from + 4));
    return b.length > 20 && text(0) === "RIFF" && text(8) === "WEBP" && text(12) === "VP8X" && (b[20] & 2) !== 0;
  }

  window.cropImage = async (from) => {
    const file = from.files[0], field = from.form.elements.crop;
    field.value = "";
    const fixed = await animatedWebP(file);
    if (from.files[0] !== file) return;
    // Where the whole image cannot be used, the server explains what is wrong.
    if (fixed && !("cropWhole" in from.dataset)) return;
    const url = URL.createObjectURL(file);
    img.src = url;
    try {
      await img.decode();
    } catch {
      URL.revokeObjectURL(url);
      return; // the server explains this one too
    }
    if (from.files[0] !== file || box.open) return;
    input = from;
    used = false;
    fingers.clear();
    W = img.naturalWidth;
    H = img.naturalHeight;
    side = largest();
    x = (W - side) / 2;
    y = (H - side) / 2;
    wholeRow.hidden = !("cropWhole" in from.dataset);
    whole.checked = whole.disabled = fixed;
    note.hidden = !fixed;
    use.textContent = "cropSave" in from.dataset ? use.dataset.save : use.dataset.pick;
    previews = from.dataset.crop.split(" ").map((size) => {
      const el = document.createElement("span"), pic = new Image();
      el.className = "crop-show";
      pic.src = url;
      pic.alt = "";
      el.append(pic);
      return { size: Number(size), el, pic };
    });
    shows.replaceChildren(...previews.map((p) => p.el));
    box.showModal();
    draw();
    stage.focus();
  };

  use.addEventListener("click", () => {
    const field = input.form.elements.crop;
    if (whole.checked) {
      field.value = "";
    } else {
      const s = Math.max(1, Math.round(side));
      field.value = [clamp(Math.round(x), 0, W - s), clamp(Math.round(y), 0, H - s), s, W, H].join(",");
    }
    used = true;
    box.close();
    if ("cropSave" in input.dataset) input.form.requestSubmit();
  });
  box.querySelector("[data-crop-cancel]").addEventListener("click", () => box.close());
  box.addEventListener("close", () => {
    URL.revokeObjectURL(img.src);
    img.removeAttribute("src");
    shows.replaceChildren();
    if (!used) {
      // No image at all is better than one that was not wanted.
      input.value = "";
      input.dispatchEvent(new Event("change", { bubbles: true }));
    }
    input.focus();
  });
}
