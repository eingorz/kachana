"use strict";

// Moving with the keyboard and the Ctrl K palette. The keys do nothing while
// somebody types and never take a combination of the browser, except Ctrl K
// and, inside the palette, Ctrl J. Uses fragment, replyTo and closePreview
// from app.js.

(() => {
  const palette = document.getElementById("palette");
  const help = document.getElementById("help");
  const toast = document.getElementById("toast");
  const threadPosts = document.getElementById("posts");
  const list = document.getElementById("items") || threadPosts;
  const currentBoard = () => {
    const item = list && list.querySelector(".sel[data-board]");
    return document.body.dataset.board || (item ? item.dataset.board : "");
  };

  // Selection

  const items = () => (list ? [...list.querySelectorAll(list === threadPosts ? ":scope > .post" : ".item")] : []);
  const selected = () => list && list.querySelector(".sel");

  // The board of the selected thread, on a phone the one with the latest post.
  function markBoard(item) {
    document.querySelectorAll(".board-row").forEach((b) => {
      if (item && b.dataset.slug === item.dataset.board) b.setAttribute("aria-current", "true");
      else b.removeAttribute("aria-current");
    });
  }

  function select(item, { focus = false } = {}) {
    if (!item) return;
    const old = selected();
    if (old !== item) {
      if (old) old.classList.remove("sel");
      item.classList.add("sel");
      if (item.dataset.preview) {
        document.querySelectorAll(".preview").forEach((p) => { p.hidden = p.id !== item.dataset.preview; });
        markBoard(item);
      }
    }
    if (!focus) return;
    // The focus goes along, so that Enter opens a thread and readers say it.
    const target = list === threadPosts ? item : item.querySelector("a");
    if (target === item) item.tabIndex = -1;
    target.focus({ preventScroll: true });
    item.scrollIntoView({ block: list === threadPosts && item.offsetHeight > innerHeight / 2 ? "start" : "nearest" });
  }

  // next finds the neighbour in the direction, also in a grid.
  function next(all, at, key) {
    if (list.classList.contains("catalog")) {
      const top = all[at].offsetTop;
      const columns = Math.max(1, all.filter((e) => e.offsetTop === all[0].offsetTop).length);
      if (key === "ArrowLeft") return at - 1;
      if (key === "ArrowRight") return at + 1;
      if (key === "ArrowUp") return at - columns < 0 ? at : at - columns;
      // From above an incomplete last row to its last card.
      return at + columns < all.length ? at + columns : all[all.length - 1].offsetTop > top ? all.length - 1 : at;
    }
    if (key === "ArrowUp") return at - 1;
    if (key === "ArrowDown") return at + 1;
    return at;
  }

  function move(key) {
    const all = items();
    if (!all.length) return false;
    const sideways = key === "ArrowLeft" || key === "ArrowRight";
    if (sideways && !list.classList.contains("catalog")) return false;
    let at = all.indexOf(selected());
    if (at < 0) {
      at = Math.max(0, all.findIndex((e) => e.getBoundingClientRect().bottom > 80));
    } else {
      const to = next(all, at, key);
      // At the ends the page scrolls as usual.
      if (to < 0 || to >= all.length || to === at) return false;
      at = to;
    }
    select(all[at], { focus: true });
    return true;
  }

  if (list) {
    list.addEventListener("focusin", (e) => select(e.target.closest(".item, .post")));
    if (list === threadPosts) list.addEventListener("click", (e) => select(e.target.closest(".post")));
    else if (list.dataset.select === "hover" && matchMedia("(hover: hover)").matches) {
      list.addEventListener("mousemove", (e) => select(e.target.closest(".item")));
    }
    const fromHash = () => {
      const post = /^#p\d+$/.test(location.hash) && document.querySelector(location.hash);
      if (post && post.matches("#posts > .post")) select(post);
    };
    addEventListener("hashchange", fromHash);
    if (list === threadPosts) fromHash();
    else if (matchMedia("(hover: hover)").matches) select(items()[0]);
    else markBoard(items()[0]);
  }

  // Keys

  const go = (href) => { location.href = href; };

  // The post on the screen of the feed.
  const inFeed = () => {
    const feed = document.getElementById("feed");
    if (!feed) return null;
    const middle = feed.getBoundingClientRect().top + feed.clientHeight / 2;
    return [...feed.querySelectorAll(".feed-post")].find((p) => p.getBoundingClientRect().bottom > middle);
  };

  function reply() {
    const seen = inFeed();
    if (seen) {
      const link = seen.querySelector(".feed-reply");
      if (link) link.click();
      return;
    }
    if (threadPosts) {
      const post = selected() || document.querySelector("#op > article");
      if (post) replyTo(post.id.slice(1));
      return;
    }
    const link = selected() && selected().querySelector('a[href^="/t/"]');
    if (link) go(`${link.getAttribute("href")}#reply`);
  }
  if (threadPosts && location.hash === "#reply") {
    const body = document.querySelector("#thread-form:not([hidden]) textarea");
    if (body) body.focus();
  }

  function newThread() {
    const board = currentBoard();
    go(board ? `/new?board=${encodeURIComponent(board)}` : "/new");
  }

  function back() {
    const form = document.querySelector("#thread-form .compose");
    if (form && (form.elements.body.value.trim() || form.elements.image.files.length)) return; // nothing typed gets lost
    const from = document.querySelector("[data-back]");
    if (from) go(from.dataset.back);
  }

  const busy = (e) => e.target.closest && e.target.closest("input, textarea, select, video, audio, details[open], dialog, [contenteditable]");

  document.addEventListener("keydown", (e) => {
    if (e.isComposing) return;
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k") {
      e.preventDefault();
      if (palette.open) palette.close();
      else openPalette();
      return;
    }
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || document.querySelector("dialog[open]")) return;
    if (e.key === "Escape") {
      const menu = document.querySelector(".menu[open]");
      if (menu) {
        menu.open = false;
        menu.querySelector("summary").focus();
      } else if (e.target.closest(".compose")) {
        e.target.blur();
      } else if (!document.fullscreenElement && !busy(e) && !escaped) {
        back();
      }
      return;
    }
    if (busy(e)) return;
    if (e.key.startsWith("Arrow")) {
      if (!e.shiftKey && move(e.key)) e.preventDefault();
      return;
    }
    if (e.repeat) return;
    if (e.key === "Enter") {
      // A focused link or button does its own thing.
      if ((e.target === document.body || e.target.id === "feed") && list !== threadPosts && open()) e.preventDefault();
      return;
    }
    const act = { r: reply, n: newThread, g: () => go("/feed"), a: switchIdentity, "?": () => showDialog(help) }[e.key.toLowerCase()];
    if (act) {
      e.preventDefault();
      act();
    }
  });

  // A preview takes the first Esc; app.js, which runs earlier, has closed it by
  // the time the handler above is called.
  let escaped = false;
  document.addEventListener("keydown", (e) => { escaped = e.key === "Escape" && !!document.querySelector(".pop"); }, true);

  function open() {
    const seen = inFeed();
    const link = seen ? seen.querySelector(".num") : selected() && selected().querySelector("a");
    if (link) link.click();
    return !!link;
  }

  // The same with a mouse

  function showDialog(d) {
    closePreview();
    document.querySelectorAll(".menu[open]").forEach((m) => { m.open = false; });
    if (!d.open) d.showModal();
  }

  document.addEventListener("click", (e) => {
    const opener = e.target.closest("[data-open]");
    if (opener && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      e.preventDefault();
      if (opener.dataset.open === "palette") openPalette();
      else showDialog(document.getElementById(opener.dataset.open));
      return;
    }
    const key = e.target.closest("[data-key]");
    if (key && key.dataset.key === "r") reply();
    else if (key) open();
    if (e.target.closest("[data-close]")) e.target.closest("dialog").close();
    if (e.target.matches("dialog")) e.target.close(); // the area around it
  });

  // Palette

  const results = document.getElementById("results");
  const input = palette.querySelector("input[name=q]");
  let asked = 0, wait = 0, pending = null, choice = -1;
  const options = () => [...results.querySelectorAll(".found")];

  function choose(i) {
    const all = options();
    choice = all.length ? (i + all.length) % all.length : -1;
    all.forEach((o, n) => o.setAttribute("aria-selected", n === choice));
    if (choice < 0) {
      input.removeAttribute("aria-activedescendant");
      return;
    }
    input.setAttribute("aria-activedescendant", all[choice].id);
    all[choice].scrollIntoView({ block: "nearest" });
  }

  async function load() {
    const n = ++asked;
    const url = `/search?${new URLSearchParams({ q: input.value, board: currentBoard(), next: location.pathname })}`;
    const r = await fetch(url, { headers: { "X-Fragment": "1" } }).catch(() => null);
    if (n !== asked) return;
    if (r && r.redirected) { // logged out meanwhile
      location.reload();
      return;
    }
    if (!r || !r.ok) {
      const p = document.createElement("p");
      p.className = "nothing error";
      p.textContent = results.dataset.offline;
      results.replaceChildren(p);
      choose(0);
      return;
    }
    const html = await r.text();
    if (n !== asked) return;
    results.replaceChildren(fragment(html));
    results.querySelectorAll(".group").forEach((g, i) => {
      const head = g.querySelector("h2");
      head.id = `group${i}`;
      g.setAttribute("role", "group");
      g.setAttribute("aria-labelledby", head.id);
    });
    options().forEach((o, i) => {
      o.id = `option${i}`;
      o.tabIndex = -1;
      o.setAttribute("role", "option");
    });
    results.scrollTop = 0;
    choose(0);
  }

  function ask(delay) {
    clearTimeout(wait);
    pending = new Promise((done) => {
      wait = setTimeout(() => load().finally(() => { pending = null; done(); }), delay);
    });
  }

  function openPalette() {
    showDialog(palette);
    input.value = "";
    input.focus();
    ask(0);
  }

  input.addEventListener("input", () => ask(90));
  results.addEventListener("mousemove", (e) => {
    const at = options().indexOf(e.target.closest(".found"));
    if (at >= 0 && at !== choice) choose(at);
  });

  palette.addEventListener("keydown", async (e) => {
    if (e.isComposing) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      choose(choice + (e.key === "ArrowDown" ? 1 : -1));
    } else if (e.ctrlKey && e.key.toLowerCase() === "j") {
      e.preventDefault();
      choose(options().findIndex((o) => o.closest(".commands")));
    }
  });

  palette.querySelector("form").addEventListener("submit", async (e) => {
    e.preventDefault();
    // Enter right after typing waits for what belongs to the text.
    const typed = input.value;
    while (pending) await pending;
    const o = options()[choice];
    if (o && palette.open && input.value === typed) o.click();
  });

  palette.addEventListener("click", (e) => {
    // A link to the page that is already open only moves within it.
    if (e.target.closest("a.found")) palette.close();
  });

  // The A key: the command of the palette without opening it.
  async function switchIdentity() {
    input.value = "";
    await load();
    const command = results.querySelector("button[name=as]");
    if (command) command.click();
  }

  palette.addEventListener("submit", async (e) => {
    const form = e.target;
    if (!form.matches('[action="/settings/identity"]')) return;
    e.preventDefault();
    const as = e.submitter.value, text = e.submitter.dataset.done;
    const body = new URLSearchParams({ csrf: form.elements.csrf.value, as });
    const r = await fetch(form.getAttribute("action"), { method: "POST", body, headers: { "X-Fragment": "1" } }).catch(() => null);
    const ok = r && r.ok && !r.redirected;
    if (ok) document.querySelectorAll(`.compose input[name=as][value=${as}]`).forEach((i) => { i.checked = true; });
    palette.close();
    toast.textContent = ok ? text : results.dataset.offline;
    toast.hidden = false;
    setTimeout(() => { toast.hidden = true; }, 3500);
  });
})();
