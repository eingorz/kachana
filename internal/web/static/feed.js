"use strict";

// The feed: one post per screen. Swiping is scroll snapping of the browser,
// the wheel and keys move by one post. Uses fragment, local and closePreview
// from app.js.

(() => {
  const feed = document.getElementById("feed");
  const note = document.getElementById("feed-note");
  const dialog = document.getElementById("feed-dialog");
  const LOOK_MS = 800;     // on the screen this long counts as seen
  const AHEAD = 4;         // posts to have ready
  const KEEP_VIDEOS = 2;   // screens around the current one with a loaded video
  const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

  let current = null, look = 0, loading = false, retry = 0, sound = false;
  let next = feed.dataset.next;
  const queue = new Set();     // seen, not reported yet
  const all = () => feed.querySelectorAll(".feed-post");
  const videoOf = (post) => post && post.querySelector("video");

  const more = feed.querySelector(".feed-more");
  if (more) more.remove();

  // Loading

  async function load() {
    if (loading || !current) return;
    let left = 0;
    for (let e = current.nextElementSibling; e; e = e.nextElementSibling) left++;
    if (left >= AHEAD) return;
    loading = true;
    clearTimeout(retry);
    try {
      let r = await fetch(`/feed/more?cursor=${encodeURIComponent(next)}`);
      if (r.status === 410) r = await fetch("/feed/more");
      if (r.redirected) {
        location.reload(); // logged out
        return;
      }
      if (!r.ok) throw new Error(r.status);
      const page = await r.json();
      next = page.next;
      add(page.html);
      note.hidden = true;
      loading = false;
      if (page.html.trim()) load();
    } catch {
      loading = false;
      note.textContent = note.dataset.offline;
      note.hidden = false;
      retry = setTimeout(load, 5000);
    }
  }

  function add(html) {
    const part = fragment(html);
    prepare(part);
    feed.append(part);
  }

  function prepare(root) {
    local(root);
    root.querySelectorAll(".feed-post").forEach((post) => {
      const v = videoOf(post);
      if (v) {
        v.controls = false;
        v.dataset.src = v.getAttribute("src");
        post.querySelector(".feed-sound").hidden = false;
      }
      watcher.observe(post);
    });
  }

  // The post on the screen

  const watcher = new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (e.isIntersecting && e.intersectionRatio >= 0.6) show(e.target);
      else if (e.target === current) show(null);
    }
  }, { root: feed, threshold: [0.6] });

  let last = null; // stays set between two posts
  function show(post) {
    if (post === current) return;
    clearTimeout(look);
    const old = videoOf(current);
    if (old) old.pause();
    current = post;
    if (!post) return;
    last = post;
    closePreview();
    startLook();
    trimVideos();
    play();
    load();
  }

  function startLook() {
    clearTimeout(look);
    if (!current || document.hidden) return;
    const post = current;
    look = setTimeout(() => {
      // The observer can be late on a slow device, so look where the post is.
      const off = Math.abs(post.getBoundingClientRect().top - feed.getBoundingClientRect().top);
      if (off > feed.clientHeight * 0.4) return;
      queue.add(post.dataset.post);
      report();
    }, LOOK_MS);
  }

  function play() {
    const v = videoOf(current);
    if (!v || document.hidden || dialog.open) return;
    v.muted = !sound;
    label(current);
    if (calm && !sound) {
      v.controls = true;
      return;
    }
    v.play().catch(() => {
      if (current !== v.closest(".feed-post") || v.muted) return;
      v.muted = true; // sound needs a fresh tap in some browsers
      label(current);
      v.play().catch(() => { v.controls = true; });
    });
  }

  function label(post) {
    const b = post.querySelector(".feed-sound");
    b.textContent = videoOf(post).muted ? b.dataset.unmute : b.dataset.mute;
  }

  // Phones allow only a few loaded videos at a time.
  function trimVideos() {
    const list = [...all()];
    const at = list.indexOf(last);
    list.forEach((post, i) => {
      const v = videoOf(post);
      if (!v) return;
      const near = Math.abs(i - at) <= KEEP_VIDEOS;
      if (near && !v.hasAttribute("src")) v.src = v.dataset.src;
      if (!near && v.hasAttribute("src")) {
        v.removeAttribute("src");
        v.load();
      }
    });
  }

  // Reporting

  let sending = false;
  async function report() {
    if (sending || !queue.size) return;
    sending = true;
    const ids = [...queue].slice(0, 100);
    const body = new URLSearchParams({ csrf: feed.dataset.csrf, posts: ids.join(",") });
    const r = await fetch("/feed/seen", { method: "POST", body }).catch(() => null);
    sending = false;
    if (r && r.ok && !r.redirected) {
      ids.forEach((id) => queue.delete(id));
      report();
    } // otherwise it goes with the next post
  }
  addEventListener("pagehide", () => {
    if (queue.size) navigator.sendBeacon("/feed/seen", new URLSearchParams({ csrf: feed.dataset.csrf, posts: [...queue].slice(0, 100).join(",") }));
  });
  document.addEventListener("visibilitychange", () => {
    clearTimeout(look);
    const v = videoOf(current);
    if (document.hidden) {
      if (v) v.pause();
    } else {
      startLook();
      play();
    }
  });

  // Moving by one post

  let goal = null, arrive = 0; // where a smooth move is heading
  function move(by) {
    const list = [...all()];
    if (goal && goal !== current) {
      // Not there yet: finish at once, so that quick presses add up and a slow
      // device never starts the same move again and again.
      goal.scrollIntoView({ behavior: "instant", block: "start" });
    } else {
      goal = current || last;
    }
    const to = list[Math.max(0, Math.min(list.length - 1, list.indexOf(goal) + by))];
    if (!to || to === goal) return;
    goal = to;
    to.scrollIntoView({ behavior: calm ? "instant" : "smooth", block: "start" });
    clearTimeout(arrive);
    arrive = setTimeout(() => {
      if (goal === to && to !== current) to.scrollIntoView({ behavior: "instant", block: "start" });
    }, 700);
  }
  feed.addEventListener("touchstart", () => { goal = null; }, { passive: true });

  // A long text scrolls inside its post first.
  function inner(target, by) {
    const box = target.closest && target.closest(".feed-body");
    if (!box || box.scrollHeight <= box.clientHeight + 1) return null;
    const room = by > 0 ? box.scrollHeight - box.clientHeight - box.scrollTop : box.scrollTop;
    return room > 1 ? box : null;
  }

  let wheelAt = 0, wheelSum = 0, moved = 0;
  feed.addEventListener("wheel", (e) => {
    if (e.ctrlKey || !e.deltaY) return;
    const now = performance.now();
    const fresh = now - wheelAt > 150; // a touchpad keeps sending for a while
    wheelAt = now;
    if (inner(e.target, e.deltaY) && now - moved > 500) return;
    e.preventDefault();
    if (fresh) wheelSum = 0;
    if (now - moved < 450) return;
    const line = e.deltaMode === 0 ? 1 : 40;
    // One gesture moves once, unless it goes on for long.
    if (!fresh && wheelSum === Infinity && now - moved < 1200) return;
    if (wheelSum === Infinity) wheelSum = 0;
    wheelSum += e.deltaY * line;
    if (Math.abs(wheelSum) < 40) return;
    move(Math.sign(wheelSum));
    wheelSum = Infinity;
    moved = now;
  }, { passive: false });

  document.addEventListener("keydown", (e) => {
    if (dialog.open || e.ctrlKey || e.metaKey || e.altKey || e.target.closest("input, textarea, select, details[open]")) return;
    const by = { ArrowDown: 1, PageDown: 1, j: 1, ArrowUp: -1, PageUp: -1, k: -1 }[e.key];
    if (!by) return;
    e.preventDefault();
    const box = current && current.querySelector(".feed-body");
    if (box && inner(box, by)) box.scrollBy({ top: by * box.clientHeight * 0.8, behavior: "smooth" });
    else move(by);
  });

  // Sound, pause and replies

  feed.addEventListener("click", (e) => {
    const post = e.target.closest(".feed-post");
    if (!post) return;
    const v = videoOf(post);
    if (e.target.closest(".feed-sound")) {
      sound = v.muted;
      play();
      return;
    }
    if (e.target === v && !v.controls) {
      if (v.paused) v.play().catch(() => {});
      else v.pause();
      return;
    }
    const reply = e.target.closest(".feed-reply");
    if (reply && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      e.preventDefault();
      openReply(reply);
    }
  });

  async function openReply(link) {
    const r = await fetch(link.href).catch(() => null);
    const form = r && r.ok && !r.redirected &&
      new DOMParser().parseFromString(await r.text(), "text/html").querySelector(".compose");
    if (!form) {
      location.href = link.href;
      return;
    }
    dialog.replaceChildren(document.adoptNode(form));
    const v = videoOf(current);
    if (v) v.pause();
    dialog.showModal();
    const text = form.elements.body;
    text.focus();
    text.setSelectionRange(text.value.length, text.value.length);
  }
  dialog.addEventListener("close", () => { dialog.replaceChildren(); play(); });
  dialog.addEventListener("click", (e) => { if (e.target === dialog) dialog.close(); });

  dialog.addEventListener("submit", async (e) => {
    e.preventDefault();
    const form = e.target;
    if (form.dataset.sending) return;
    form.dataset.sending = "1";
    const fail = (text) => {
      let p = form.querySelector(".error");
      if (!p) {
        p = document.createElement("p");
        p.className = "error";
        p.setAttribute("role", "alert");
        form.prepend(p);
      }
      p.textContent = text;
    };
    const r = await fetch(form.getAttribute("action"), { method: "POST", body: new FormData(form) }).catch(() => null);
    delete form.dataset.sending;
    if (r && r.ok && r.redirected) {
      dialog.close();
      note.textContent = note.dataset.sent;
      note.hidden = false;
      setTimeout(() => { note.hidden = true; }, 3000);
      return;
    }
    const page = r && new DOMParser().parseFromString(await r.text(), "text/html");
    const error = page && page.querySelector(".error, main > .narrow p");
    fail(error ? error.textContent : note.dataset.offline);
  });

  prepare(document);
  feed.focus({ preventScroll: true });
})();
