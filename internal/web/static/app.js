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
  post.querySelectorAll("form").forEach((e) => e.remove());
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
  if (e.target.matches(".reactions, .picker") && e.submitter) {
    e.preventDefault();
    react(e.target, e.submitter);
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
