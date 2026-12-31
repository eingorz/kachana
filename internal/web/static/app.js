"use strict";

// Everything works without this file; it only makes things nicer.

const local = (root) => root.querySelectorAll("time").forEach((t) => {
  const d = new Date(t.dateTime);
  if (isNaN(d)) return;
  t.title = d.toLocaleString(document.documentElement.lang);
  t.textContent = d.toLocaleString(document.documentElement.lang, { dateStyle: "medium", timeStyle: "short" });
});
local(document);

// Previews of >>quotes

const touch = matchMedia("(hover: none)").matches;
const cache = new Map();
let pop = null, wanted = null;

function closePreview() {
  wanted = null;
  if (pop) pop.remove();
  pop = null;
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
  pop = document.createElement("div");
  pop.className = "pop";
  pop.innerHTML = html;
  pop.querySelectorAll("[id]").forEach((e) => e.removeAttribute("id"));
  pop.querySelectorAll("form").forEach((e) => e.remove());
  local(pop);
  document.body.append(pop);
  const r = link.getBoundingClientRect();
  const left = Math.max(12, Math.min(r.left, innerWidth - pop.offsetWidth - 12));
  const below = r.bottom + 6 + pop.offsetHeight <= innerHeight || r.top < pop.offsetHeight + 6;
  pop.style.left = `${left + scrollX}px`;
  pop.style.top = `${(below ? r.bottom + 6 : r.top - 6 - pop.offsetHeight) + scrollY}px`;
}

if (!touch) {
  document.addEventListener("mouseover", (e) => {
    const link = e.target.closest("a.quote[data-post]");
    if (link && link !== wanted && !link.closest(".pop")) openPreview(link);
    else if (!link && !e.target.closest(".pop")) closePreview();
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

  const menu = document.querySelector(".menu[open]");
  if (menu && !menu.contains(t)) menu.open = false;

  // № puts the quote into the reply form
  const num = t.closest("a[data-quote]");
  const body = document.querySelector("#reply textarea");
  if (num && body) {
    e.preventDefault();
    const before = body.value.slice(0, body.selectionStart);
    const text = `${before && !before.endsWith("\n") ? "\n" : ""}>>${num.dataset.quote}\n`;
    body.setRangeText(text, body.selectionStart, body.selectionEnd, "end");
    body.focus();
    body.scrollIntoView({ block: "center" });
    return;
  }

  // Images open in place
  const image = t.closest("a.image");
  if (image && !image.closest(".pop") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
    e.preventDefault();
    const img = image.querySelector("img");
    const open = image.parentElement.classList.toggle("open");
    img.src = open ? img.dataset.full : `${img.dataset.full}?thumb`;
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
});

document.addEventListener("submit", (e) => {
  const q = e.target.dataset.confirm;
  if (q && !confirm(q)) {
    e.preventDefault();
    return;
  }
  // One post per click, also on a slow connection.
  if (e.target.matches(".compose")) {
    if (e.target.dataset.sent) e.preventDefault();
    e.target.dataset.sent = "1";
  }
});
addEventListener("pageshow", () => document.querySelectorAll(".compose").forEach((f) => delete f.dataset.sent));

// Picked file: name and a small preview; an image can also be pasted.

function showPicked(input) {
  const span = input.nextElementSibling;
  const file = input.files[0];
  span.textContent = file ? file.name : span.dataset.empty;
  const form = input.closest(".compose");
  if (!form) return;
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
