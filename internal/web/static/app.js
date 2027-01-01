"use strict";

// Everything works without this file; it only makes things nicer.

const local = (root) => root.querySelectorAll("time").forEach((t) => {
  const d = new Date(t.dateTime), lang = document.documentElement.lang;
  if (isNaN(d)) return;
  t.title = d.toLocaleString(lang);
  if (t.classList.contains("ago")) return; // the same everywhere
  const today = t.classList.contains("clock") && d.toDateString() === new Date().toDateString();
  t.textContent = today
    ? `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`
    : t.classList.contains("clock") && Date.now() - d < 300 * 864e5
      ? d.toLocaleString(lang, { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" })
      : d.toLocaleString(lang, { dateStyle: "medium", timeStyle: "short" });
});
local(document);

// Previews of >>quotes

const touch = matchMedia("(hover: none)").matches;
const cache = new Map();
let pop = null, wanted = null, picking = false;

function closePreview() {
  wanted = null;
  picking = false;
  if (pop) pop.remove();
  pop = null;
}

// showPop puts nodes into a box next to the link.
function showPop(link, ...nodes) {
  pop = document.createElement("div");
  pop.className = "pop";
  pop.append(...nodes);
  document.body.append(pop);
  const r = link.getBoundingClientRect();
  const left = Math.max(12, Math.min(r.left, innerWidth - pop.offsetWidth - 12));
  const below = r.bottom + 6 + pop.offsetHeight <= innerHeight || r.top < pop.offsetHeight + 6;
  pop.style.left = `${left + scrollX}px`;
  pop.style.top = `${(below ? r.bottom + 6 : r.top - 6 - pop.offsetHeight) + scrollY}px`;
}

async function openPreview(link) {
  closePreview();
  wanted = link;
  const id = link.dataset.post;
  if (!cache.has(id)) {
    cache.set(id, fetch(`/p/${id}/preview`).then((r) => {
      if (!r.ok || r.redirected) throw new Error(r.status);
      return r.text();
    }));
  }
  let html;
  try {
    html = await cache.get(id);
  } catch {
    cache.delete(id);
    return;
  }
  if (wanted !== link) return;
  const post = fragment(html);
  post.querySelectorAll("[id]").forEach((e) => e.removeAttribute("id"));
  // Not remove(): a form with a button of that name hides the method.
  post.querySelectorAll("form").forEach((e) => e.replaceWith());
  local(post);
  showPop(link, post);
}

function fragment(html) {
  const t = document.createElement("template");
  t.innerHTML = html;
  return t.content;
}

// Reactions: the picker comes from its own page, a click replaces the row of
// buttons under the post.

async function openPicker(link) {
  closePreview();
  wanted = link;
  picking = true;
  const r = await fetch(link.href).catch(() => null);
  if (wanted !== link) return;
  if (!r || !r.ok || r.redirected) {
    location.href = link.href;
    return;
  }
  const page = new DOMParser().parseFromString(await r.text(), "text/html");
  if (wanted === link) showPop(link, page.querySelector(".picker"));
}

async function react(form, button) {
  const path = form.getAttribute("action");
  const body = new URLSearchParams({ csrf: form.elements.csrf.value, [button.name]: button.value });
  const r = await fetch(path, { method: "POST", body, headers: { "X-Fragment": "1" } }).catch(() => null);
  if (!r || !r.ok || r.redirected) {
    form.classList.add("failed");
    return;
  }
  const html = await r.text();
  if (form.closest(".pop")) closePreview();
  document.querySelectorAll(`.reactions[action="${path}"]`).forEach((e) => e.replaceWith(fragment(html)));
}

if (!touch) {
  document.addEventListener("mouseover", (e) => {
    const link = e.target.closest("a.quote[data-post]");
    if (link && link !== wanted && !link.closest(".pop")) openPreview(link);
    else if (!link && !picking && !e.target.closest(".pop")) closePreview();
  });
}
document.addEventListener("keydown", (e) => { if (e.key === "Escape") closePreview(); });

document.addEventListener("click", (e) => {
  const t = e.target;

  const quote = t.closest("a.quote[data-post]");
  if (touch && quote && !quote.closest(".pop") && wanted !== quote) {
    // First tap shows the preview, second one follows the link.
    e.preventDefault();
    openPreview(quote);
    return;
  }
  if (!t.closest(".pop") || quote) closePreview();

  const add = t.closest(".react-add");
  if (add && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    openPicker(add);
    return;
  }

  document.querySelectorAll(".menu[open]").forEach((menu) => { if (!menu.contains(t)) menu.open = false; });

  // The number of a post starts a reply to it
  const num = t.closest("a[data-quote]");
  if (num && document.querySelector("#thread-form .compose")) {
    e.preventDefault();
    replyTo(num.dataset.quote);
    return;
  }
  if (t.closest(".reply-to")) {
    const form = t.closest(".compose");
    setTarget(form, "");
    form.elements.body.focus();
    return;
  }

  // Images open in place
  const image = t.closest("a.image");
  // The picture of a thread is there in full size, its link leads to the file.
  if (image && !image.closest(".pop, .first") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    const img = image.querySelector("img");
    const open = image.parentElement.classList.toggle("open");
    img.dataset.small ??= img.getAttribute("src");
    img.src = open ? img.dataset.full : img.dataset.small;
    return;
  }

  const copy = t.closest("[data-copy]");
  if (copy) {
    const input = copy.previousElementSibling;
    input.select();
    // The Clipboard API is missing on plain HTTP outside localhost.
    const done = navigator.clipboard ? navigator.clipboard.writeText(input.value) : Promise.resolve(document.execCommand("copy"));
    done.then(() => { copy.textContent = copy.dataset.done; }).catch(() => {});
    return;
  }

  const swatch = t.closest(".swatch");
  if (swatch) {
    const input = swatch.parentElement.querySelector("input[type=color]");
    input.value = swatch.dataset.color;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }
});

document.addEventListener("input", (e) => {
  if (e.target.type === "color") {
    const box = e.target.form.elements.accent_default;
    if (box) box.checked = false;
  }
  // The setup shows the chosen colour and theme before they are saved.
  if (e.target.closest("[data-look]")) {
    if (e.target.name === "theme") document.documentElement.dataset.theme = e.target.value;
    if (e.target.name === "accent") document.querySelector('link[href^="/accent/"]').href = `/accent/${e.target.value.slice(1)}`;
  }
});

document.addEventListener("submit", (e) => {
  const q = e.target.dataset.confirm;
  if (q && !confirm(q)) {
    e.preventDefault();
    return;
  }
  if (e.target.matches(".reactions, .picker") && e.submitter) {
    e.preventDefault();
    react(e.target, e.submitter);
    return;
  }
  // One post per click, also on a slow connection.
  if (e.target.matches(".compose")) {
    if (e.target.dataset.sent) {
      e.preventDefault();
      return;
    }
    e.target.dataset.sent = "1";
    const to = e.target.dataset.to;
    if (to) {
      e.target.elements.body.value = `>>${to}\n${e.target.elements.body.value}`;
      setTarget(e.target, "");
    }
  }
});
addEventListener("pageshow", () => document.querySelectorAll(".compose").forEach((f) => { delete f.dataset.sent; grow(f.elements.body); }));

// The first quoted post stands in front of the field, further ones go to the
// text where the cursor is.

function setTarget(form, id) {
  const button = form.querySelector(".reply-to");
  form.dataset.to = id;
  button.hidden = !id;
  button.textContent = id && `>>${id}`;
  button.setAttribute("aria-label", id ? button.dataset.label.replace("%s", `>>${id}`) : "");
}

function replyTo(id) {
  const form = document.querySelector("#thread-form .compose");
  if (!form || form.parentElement.hidden) return;
  const body = form.elements.body;
  if (!body.value.trim()) {
    setTarget(form, id);
  } else {
    const before = body.value.slice(0, body.selectionStart);
    body.setRangeText(`${before && !before.endsWith("\n") ? "\n" : ""}>>${id}\n`, body.selectionStart, body.selectionEnd, "end");
    grow(body);
  }
  body.focus();
}

function grow(body) {
  if (!body || !body.closest("#thread-form")) return;
  body.style.height = "";
  if (body.scrollHeight > body.clientHeight) body.style.height = `${body.scrollHeight}px`;
}
document.addEventListener("input", (e) => { if (e.target.name === "body") grow(e.target); });
document.addEventListener("keydown", (e) => {
  if (e.key !== "Enter" || !(e.ctrlKey || e.metaKey) || e.isComposing || !e.target.matches(".compose textarea, .compose input")) return;
  e.preventDefault();
  e.target.form.requestSubmit();
});

// Picked file: name and a small preview; it can also be pasted. The server
// cannot decode videos, so the browser makes the preview of one.

const isVideo = (file) => !!file && file.type.startsWith("video/");

// makePoster puts a picture from near the start of the video into the form.
// When it fails, or the form goes out sooner, the server has a substitute.
function makePoster(input, video) {
  const file = input.files[0];
  const poster = input.form.elements.poster;
  video.addEventListener("loadeddata", () => {
    video.currentTime = Math.min(1, (video.duration || 0) / 4);
  }, { once: true });
  video.addEventListener("seeked", () => {
    const scale = Math.min(1, 960 / Math.max(video.videoWidth, video.videoHeight));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(video.videoWidth * scale));
    canvas.height = Math.max(1, Math.round(video.videoHeight * scale));
    canvas.getContext("2d").drawImage(video, 0, 0, canvas.width, canvas.height);
    canvas.toBlob((blob) => {
      if (!blob || input.files[0] !== file) return;
      const data = new DataTransfer();
      data.items.add(new File([blob], "poster.jpg", { type: blob.type }));
      poster.files = data.files;
    }, "image/jpeg", 0.85);
  }, { once: true });
}

function showPicked(input) {
  const span = input.nextElementSibling;
  const file = input.files[0];
  span.textContent = file ? file.name : span.dataset.empty;
  // A picked logo or mascot is there to be used.
  const own = file && input.form.querySelector(".uses [data-own]");
  if (own && !/outline|colour|invert/.test(input.form.elements.use.value)) own.checked = true;
  if (file && input.dataset.crop && window.cropImage) cropImage(input);
  const form = input.closest(".compose");
  if (!form) return;
  input.setCustomValidity(isVideo(file) && file.size > Number(input.dataset.max) ? input.dataset.tooBig : "");
  input.reportValidity();
  form.elements.poster.value = "";
  const old = form.querySelector(".picked");
  if (old) {
    URL.revokeObjectURL(old.src);
    old.remove();
  }
  if (file && file.type.startsWith("image/")) {
    const img = new Image();
    img.className = "picked";
    img.alt = "";
    img.src = URL.createObjectURL(file);
    form.querySelector(".compose-row").before(img);
  } else if (isVideo(file)) {
    const video = document.createElement("video");
    video.className = "picked";
    video.muted = video.playsInline = true;
    video.preload = "auto";
    makePoster(input, video);
    video.src = URL.createObjectURL(file);
    form.querySelector(".compose-row").before(video);
  }
}
document.addEventListener("change", (e) => { if (e.target.type === "file") showPicked(e.target); });
document.addEventListener("paste", (e) => {
  const form = e.target.closest && e.target.closest(".compose");
  if (!form || !e.clipboardData.files.length) return;
  e.preventDefault();
  form.elements.image.files = e.clipboardData.files;
  showPicked(form.elements.image);
});

// The first post stays in sight while the replies scroll. One that is higher
// than the window first scrolls to its end.

const side = document.querySelector(".side");
if (side) {
  const settle = () => {
    const css = getComputedStyle(document.body), px = (name) => parseFloat(css.getPropertyValue(name)) || 0;
    const form = document.getElementById("thread-form");
    const room = innerHeight - px("--keys") - (form ? form.offsetHeight : 0);
    side.style.top = `${Math.min(px("--bar"), room - side.offsetHeight)}px`;
  };
  new ResizeObserver(settle).observe(side);
  addEventListener("resize", settle);
  settle();
}

// Charts: one stop for the Tab key, arrows go from column to column.

document.querySelectorAll(".plot").forEach((plot) => {
  const cols = [...plot.querySelectorAll(".col")];
  const stop = (i) => cols.forEach((c, k) => c.setAttribute("tabindex", k === i ? 0 : -1));
  stop(cols.length - 1);
  plot.addEventListener("focusin", (e) => stop(cols.indexOf(e.target.closest(".col"))));
  plot.addEventListener("keydown", (e) => {
    const now = cols.indexOf(e.target.closest(".col"));
    const to = { ArrowLeft: now - 1, ArrowRight: now + 1, Home: 0, End: cols.length - 1 }[e.key];
    if (to === undefined || e.ctrlKey || e.metaKey || e.altKey) return;
    e.preventDefault();
    e.stopPropagation();
    cols[Math.min(Math.max(to, 0), cols.length - 1)].focus();
  });
});

// The logo and the mascot as they will look in both themes, before they are
// saved. A text is drawn by the server.

// belongsToLight is Dark in internal/media/brand.go, which has the last word.
function belongsToLight(img) {
  const canvas = document.createElement("canvas"), scale = Math.min(1, 800 / Math.max(img.naturalWidth, img.naturalHeight));
  const w = canvas.width = Math.max(1, Math.round(img.naturalWidth * scale)), h = canvas.height = Math.max(1, Math.round(img.naturalHeight * scale));
  const context = canvas.getContext("2d");
  context.drawImage(img, 0, 0, w, h);
  const { data } = context.getImageData(0, 0, w, h);
  let [left, top, right, bottom] = [w, h, -1, -1];
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (data[(y * w + x) * 4 + 3] <= 12) continue;
      [left, top, right, bottom] = [Math.min(left, x), Math.min(top, y), Math.max(right, x), Math.max(bottom, y)];
    }
  }
  let all = 0, weight = 0, edge = 0, filled = 0, around = 0;
  for (let y = top; y <= bottom; y++) {
    for (let x = left; x <= right; x++) {
      const i = (y * w + x) * 4, a = data[i + 3], l = 0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2];
      all += a * l;
      weight += a;
      if (x !== left && x !== right && y !== top && y !== bottom) continue;
      around++;
      if (a > 127) {
        edge += l;
        filled++;
      }
    }
  }
  const mean = all / weight, back = edge / Math.max(filled, 1);
  return filled > 0.9 * around && Math.abs(back - mean) > 1 ? back >= 128 : mean < 128;
}

document.querySelectorAll("[data-shows]").forEach((shows) => {
  const kind = shows.dataset.shows, form = shows.closest("form");
  const { use, logo_text: text, invert, image } = form.elements;
  const panes = [...shows.children], saved = panes.map((p) => [...p.childNodes]);
  const state = () => [use.value, text && text.value, invert.value, image.files.length].join("\n"), was = state();
  let wait = 0, asked = 0, picked = "";

  const load = (src) => new Promise((done) => {
    const img = new Image();
    img.onload = () => done(img);
    img.onerror = () => done(null);
    img.src = src;
  });
  // Like the templates "logo" and "mascot-image".
  function tint(src, img) {
    const e = document.createElement("span");
    e.className = `${kind} tint`;
    e.style.mask = `url("${src}") center / contain no-repeat`;
    if (img) e.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
    return e;
  }
  async function draw() {
    if (use.value === "off") return () => [];
    if (kind === "logo" && /text|default/.test(use.value)) {
      const written = use.value === "text" ? text.value : "";
      const r = await fetch(`/admin/instance/wordmark?text=${encodeURIComponent(written)}`).catch(() => null);
      if (!r || !r.ok || r.redirected) return null;
      const html = await r.text();
      return () => [fragment(html)];
    }
    if (use.value === "default") return () => [tint("/static/mark.svg")];
    const src = picked || shows.dataset.picture, img = src && await load(src);
    if (!img) return null;
    if (use.value === "outline") return () => [tint(src, img)];
    const theme = use.value !== "invert" ? "" : invert.value !== "auto" ? invert.value : belongsToLight(img) ? "dark" : "light";
    return () => {
      const e = img.cloneNode();
      e.className = theme ? `${kind} invert-${theme}` : kind;
      e.alt = "";
      e.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
      return [e];
    };
  }
  async function show() {
    const n = ++asked, make = state() === was ? null : await draw();
    if (n === asked) panes.forEach((p, i) => p.replaceChildren(...(make ? make() : saved[i])));
  }
  if (text) {
    text.addEventListener("input", () => {
      use.value = "text";
      clearTimeout(wait);
      wait = setTimeout(show, 150);
    });
  }
  form.addEventListener("change", (e) => {
    if (e.target === invert) use.value = "invert";
    if (e.target === image) {
      URL.revokeObjectURL(picked);
      picked = image.files[0] ? URL.createObjectURL(image.files[0]) : "";
      setTimeout(show); // showPicked may choose how to use it
      return;
    }
    if (e.target !== text) show();
  });
});

// Live thread: the server sends posts as it would render them for this user.

const posts = document.querySelector("#posts[data-live]");
let source = null, retry = 0;

// keepPicture replaces everything in the old post except the picture. Moving a
// video would start it over, so what is around it changes level by level.
function keepPicture(old, a, post, b) {
  while (a !== old) {
    const [box, fresh] = [a.parentNode, b.parentNode];
    [...box.childNodes].forEach((e) => { if (e !== a) box.removeChild(e); });
    while (fresh.firstChild !== b) box.insertBefore(fresh.firstChild, a);
    while (b.nextSibling) box.append(b.nextSibling);
    [a, b] = [box, fresh];
  }
}

function applyLive(u) {
  const at = new Map([...document.querySelectorAll("#op > article, #posts > article")].map((e) => [e.id, e]));
  const sent = new Map(u.posts.map((p) => [`p${p.id}`, p.html]));
  for (const id of u.ids) {
    const old = at.get(`p${id}`);
    at.delete(`p${id}`);
    const html = sent.get(`p${id}`);
    if (!html) continue;
    cache.delete(String(id));
    const post = fragment(html).querySelector("article");
    local(post);
    if (!old) {
      posts.append(post);
      continue;
    }
    // A picture that did not change stays, so it neither blinks nor closes and
    // a video plays on.
    const [a, b] = [old, post].map((e) => e.querySelector(".image, .video"));
    const file = (e) => (e.dataset.full || e.querySelector("img").dataset.full);
    if (a && b && file(a) === file(b)) {
      keepPicture(old, a, post, b);
      continue;
    }
    if (old.classList.contains("sel")) post.classList.add("sel");
    const focused = old === document.activeElement;
    old.replaceWith(post);
    if (focused) {
      post.tabIndex = -1;
      post.focus({ preventScroll: true });
    }
  }
  at.forEach((e) => e.remove());
  document.getElementById("thread-status").innerHTML = u.status;
  document.getElementById("thread-closed").innerHTML = u.closed;
  document.getElementById("gallery").innerHTML = u.gallery;
  const form = document.getElementById("thread-form");
  if (form) form.hidden = u.closed !== "";
  posts.dataset.rev = u.rev;
}

// Not a reload: this page may be the answer to a sent form.
const page = posts && posts.dataset.live.replace(/\/live$/, "");
const leave = () => location.replace(page);

function closeLive() {
  clearTimeout(retry);
  if (source) source.close();
  source = null;
}

function openLive() {
  closeLive();
  source = new EventSource(`${posts.dataset.live}?rev=${posts.dataset.rev}`);
  source.onopen = () => { document.getElementById("live").hidden = false; };
  source.onmessage = (e) => applyLive(JSON.parse(e.data));
  // Logged out, banned, or the thread is gone: the server decides what to show.
  source.addEventListener("end", () => { closeLive(); leave(); });
  source.onerror = async () => {
    document.getElementById("live").hidden = true;
    // After a dropped connection the browser reconnects on its own.
    if (!source || source.readyState !== EventSource.CLOSED) return;
    closeLive();
    const r = await fetch(page, { method: "HEAD" }).catch(() => null);
    if (r && (r.redirected || r.status === 404)) leave();
    else if (!document.hidden) retry = setTimeout(openLive, 15000);
  };
}

if (posts) {
  // Only the visible tab is connected: browsers allow few connections to one
  // server. Coming back brings everything that happened meanwhile.
  const update = () => (document.hidden ? closeLive() : openLive());
  document.addEventListener("visibilitychange", update);
  addEventListener("pageshow", update);
  addEventListener("pagehide", closeLive);
}
