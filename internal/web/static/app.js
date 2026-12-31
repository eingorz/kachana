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

// Live thread: the server sends posts as it would render them for this user.

const posts = document.querySelector("#posts[data-live]");
let source = null, retry = 0;

function applyLive(u) {
  const at = new Map([...posts.children].map((e) => [e.id, e]));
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
    const [a, b] = [old, post].map((e) => e.querySelector(".post-main"));
    const same = (sel) => [a, b].map((e) => { const x = e.querySelector(sel); return x ? x.dataset.full || x.innerHTML : ""; });
    const [t1, t2] = same(".text"), [i1, i2] = same(".image img, .video");
    if (t1 !== t2 || i1 !== i2) {
      old.replaceWith(post);
      continue;
    }
    // Everything around it is replaced. Moving a video would start it over.
    [...old.childNodes].forEach((e) => { if (e !== a) old.removeChild(e); });
    while (post.firstChild !== b) a.before(post.firstChild);
    b.remove();
    old.append(...post.childNodes);
  }
  at.forEach((e) => e.remove());
  document.getElementById("thread-status").innerHTML = u.status;
  document.getElementById("thread-closed").innerHTML = u.closed;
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
  source.onmessage = (e) => applyLive(JSON.parse(e.data));
  // Logged out, banned, or the thread is gone: the server decides what to show.
  source.addEventListener("end", () => { closeLive(); leave(); });
  source.onerror = async () => {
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
