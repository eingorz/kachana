"use strict";

// Moving with the keyboard, the same on every page, and the Ctrl K palette. Up
// and down choose an item, left and right a tab or a board (in the catalog
// a card), Enter opens it. The keys do nothing while somebody types and never take a combination of the browser, except Ctrl K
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

  // Everything the arrows can choose, in the order of the page. A new kind of
  // row belongs here and, for its look, to "What is selected" in app.css.
  const ITEMS = [
    ".item", ".posts > .post", ".narrow .found", ".list > li", ".stat tbody tr", ".chart-box", ".facts > dt",
    ".fields > .field", ".brand-form", ".push", ".cat > .head", ".brd", "details.add",
    ".narrow > form.inline:not(.search)", ".pager a",
  ].join();
  const main = document.getElementById("main");
  const visible = (e) => e.getClientRects().length > 0;
  const items = () => [...main.querySelectorAll(ITEMS)].filter(visible);
  const selected = () => [...main.querySelectorAll(".sel")].find(visible);
  // Rows of links above the items: the boards in the top bar, tabs, periods.
  const strips = () => [...document.querySelectorAll(".quick, main .tabs")].filter((s) => visible(s) && s.querySelector("a:not([aria-current])"));
  let last = null; // what was selected before the focus went to a strip

  // What Enter opens, if anything. Never a button of the row, it could delete.
  function link(item) {
    if (item.matches("a, button")) return item;
    if (item.matches("form, .field, .push, .chart-box, #posts > .post")) return null;
    if (item.matches("dt")) return item.nextElementSibling.querySelector("a");
    return item.querySelector(item.matches(".post, .reported > li") ? ".num[href^='/t/']" : "summary, a[href]");
  }

  // A row without a link is entered: the focus goes to its first field.
  const field = (item) => (item.matches(".post") ? null
    : [...item.querySelectorAll(".col[tabindex='0'], input:not([type=hidden], :disabled), select, textarea, button.primary, .field > button")].find(visible));

  const threadOf = (item) => {
    const a = item && !document.body.matches(".page-archive") && (item.matches("a") ? item : item.querySelector('a[href^="/t/"]'));
    return a && a.pathname.startsWith("/t/") ? a.pathname : "";
  };

  // The board of the selected thread, on a phone the one with the latest post.
  function markBoard(item) {
    document.querySelectorAll(".board-row").forEach((b) => {
      if (item && b.dataset.slug === item.dataset.board) b.setAttribute("aria-current", "true");
      else b.removeAttribute("aria-current");
    });
  }

  function select(item, { focus = false, up = false } = {}) {
    if (!item) return;
    const old = selected();
    if (old !== item) {
      if (old) old.classList.remove("sel");
      item.classList.add("sel");
      if (item.dataset.preview) {
        document.querySelectorAll(".preview").forEach((p) => { p.hidden = p.id !== item.dataset.preview; });
        markBoard(item);
      }
      hints();
    }
    if (!focus) return;
    // The focus goes along, so that Enter opens it and readers say it.
    const target = link(item) || item;
    if (target === item && !item.matches("a, button")) item.tabIndex = -1;
    target.focus({ preventScroll: true });
    const { top, bottom } = view(), high = item.offsetHeight;
    const block = high > bottom - top ? (up ? "end" : "start") : item.matches(".post") && high > innerHeight / 2 ? "start" : "nearest";
    item.scrollIntoView({ block });
  }

  // The part of the window that no bar covers.
  function view() {
    const css = getComputedStyle(document.documentElement);
    return { top: parseFloat(css.scrollPaddingTop) || 0, bottom: innerHeight - (parseFloat(css.scrollPaddingBottom) || 0) };
  }

  // An item higher than the window is read to its end before the next one.
  function scrollWithin(item, key, repeat) {
    const { top, bottom } = view(), r = item.getBoundingClientRect(), page = document.documentElement;
    if (r.height <= bottom - top || r.top >= bottom || r.bottom <= top) return false;
    const rest = key === "ArrowDown" ? r.bottom - bottom : key === "ArrowUp" ? top - r.top : 0;
    const room = key === "ArrowDown" ? page.scrollHeight - innerHeight - scrollY : scrollY;
    if (rest <= 1 || room <= 1) return false;
    const by = Math.min(rest, (bottom - top) * 0.4) * (key === "ArrowDown" ? 1 : -1);
    const calm = repeat || matchMedia("(prefers-reduced-motion: reduce)").matches;
    scrollBy({ top: by, behavior: calm ? "instant" : "smooth" });
    return true;
  }

  // next finds the neighbour in the direction, also in a grid.
  function next(all, at, key) {
    const grid = all[at].closest(".catalog");
    if (grid) {
      const cards = all.filter((e) => grid.contains(e)), i = cards.indexOf(all[at]), first = at - i;
      const columns = cards.filter((e) => e.offsetTop === cards[0].offsetTop).length;
      if (key === "ArrowLeft") return i > 0 ? at - 1 : at;
      if (key === "ArrowRight") return i < cards.length - 1 ? at + 1 : at;
      if (key === "ArrowUp") return i < columns ? first - 1 : at - columns;
      if (i + columns < cards.length) return at + columns;
      // From above an incomplete last row to its last card.
      return first + (cards[cards.length - 1].offsetTop > all[at].offsetTop ? cards.length - 1 : cards.length);
    }
    return at + (key === "ArrowUp" ? -1 : 1);
  }

  // The focus alone marks the place in a strip.
  function enter(strip, by = 0) {
    const links = [...strip.querySelectorAll("a")];
    const now = links.findIndex((a) => a.hasAttribute("aria-current"));
    const to = now < 0 ? 0 : Math.min(Math.max(now + by, 0), links.length - 1);
    const item = selected();
    if (item) {
      last = item;
      item.classList.remove("sel");
    }
    links[to].focus({ preventScroll: true });
    links[to].scrollIntoView({ block: "nearest", inline: "nearest" });
    return true;
  }

  function move(key, repeat) {
    const all = items(), rows = strips();
    const sideways = key === "ArrowLeft" || key === "ArrowRight", by = key === "ArrowLeft" || key === "ArrowUp" ? -1 : 1;
    const strip = rows.findIndex((s) => s.contains(document.activeElement));
    if (strip >= 0) {
      if (sideways) {
        const links = [...rows[strip].querySelectorAll("a")], to = links[links.indexOf(document.activeElement) + by];
        if (to) {
          to.focus({ preventScroll: true });
          to.scrollIntoView({ block: "nearest", inline: "nearest" });
        }
        return true;
      }
      if (rows[strip + by]) return enter(rows[strip + by]);
      if (by < 0 || !all.length) return false;
      select(all.includes(last) ? last : all[0], { focus: true });
      return true;
    }
    let at = all.indexOf(selected());
    if (sideways && !(at < 0 ? all[0] : all[at])?.closest(".catalog")) {
      return rows.length > 0 && enter(rows[rows.length - 1], by);
    }
    if (!all.length) return false;
    if (at < 0) {
      at = Math.max(0, all.findIndex((e) => e.getBoundingClientRect().bottom > 80));
    } else {
      if (!sideways && scrollWithin(all[at], key, repeat)) return true;
      const to = next(all, at, key);
      if (to < 0 && rows.length) {
        // The top bar is always there, so the page goes up first.
        const above = rows[rows.length - 1];
        return above.matches(".quick") && scrollY > 0 ? false : enter(above);
      }
      // At the ends the page scrolls as usual.
      if (to < 0 || to >= all.length || to === at) return false;
      at = to;
    }
    select(all[at], { focus: true, up: key === "ArrowUp" });
    return true;
  }

  main.addEventListener("focusin", (e) => {
    const item = e.target.closest(ITEMS);
    // A tap or a field that is being filled in selects nothing.
    if (item && (list && list.contains(item) || e.target.matches(":focus-visible") && !busy(e))) select(item);
  });
  if (list) {
    if (list === threadPosts) list.addEventListener("click", (e) => select(e.target.closest(".post")));
    else if (list.dataset.select === "hover" && matchMedia("(hover: hover)").matches) {
      list.addEventListener("mousemove", (e) => select(e.target.closest(".item")));
    }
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
      const item = selected(), post = item && item.matches(".post") ? item : document.querySelector("#op > article");
      if (post) replyTo(post.id.slice(1));
      return;
    }
    const thread = threadOf(selected());
    if (thread) go(`${thread}#reply`);
  }
  if (threadPosts && location.hash === "#reply") {
    const body = document.querySelector("#thread-form:not([hidden]) textarea");
    if (body) body.focus();
  }

  // The handle of a row that can be moved, see sort.js.
  const handle = (item) => {
    const grip = item && item.querySelector(".grip");
    return grip && visible(grip) ? grip : null;
  };
  function grab() {
    const grip = handle(selected());
    if (grip) grip.focus();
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

  const busy = (e) => e.target.closest && e.target.closest("input, textarea, select, video, audio, .menu[open], dialog, [contenteditable]");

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
      } else if (e.target.closest(".grip")) {
        select(e.target.closest(ITEMS), { focus: true });
      } else if (e.target.closest(".compose")) {
        e.target.blur();
      } else if (busy(e) && !document.fullscreenElement && !escaped) {
        // Out of a field back to its row.
        const item = e.target.closest(ITEMS);
        if (item) select(item, { focus: true });
        else e.target.blur();
      } else if (!document.fullscreenElement && !busy(e) && !escaped) {
        back();
      }
      return;
    }
    if (e.key === "Enter" && e.repeat && entered) e.preventDefault(); // held, it must not send the form
    if (busy(e)) return;
    if (e.key.startsWith("Arrow")) {
      if (!e.shiftKey && move(e.key, e.repeat)) e.preventDefault();
      return;
    }
    if (e.repeat) return;
    if (e.key === "Enter") {
      // A focused link or button does its own thing.
      if ((e.target === document.body || e.target.id === "feed" || e.target === selected() && !e.target.matches("a, button")) && open()) {
        e.preventDefault();
        entered = true;
      }
      return;
    }
    const act = { r: reply, n: newThread, g: () => go("/feed"), m: grab, a: switchIdentity, "?": () => showDialog(help) }[e.key.toLowerCase()];
    if (act) {
      e.preventDefault();
      act();
    }
  });

  let entered = false;
  document.addEventListener("keyup", (e) => { if (e.key === "Enter") entered = false; });

  // A preview takes the first Esc; app.js, which runs earlier, has closed it by
  // the time the handler above is called.
  let escaped = false;
  document.addEventListener("keydown", (e) => { escaped = e.key === "Escape" && !!document.querySelector(".pop"); }, true);

  function open() {
    const seen = inFeed(), item = selected();
    const to = seen ? seen.querySelector(".num") : item && link(item);
    if (to) {
      to.click();
      return true;
    }
    const into = item && field(item);
    if (into) into.focus();
    return !!into;
  }

  // The bar at the bottom shows only the keys that do something right now.
  function hints() {
    const at = document.activeElement, feed = document.querySelector("#feed .feed-post"), item = selected();
    const form = document.getElementById("thread-form"), all = items(), rows = strips();
    const carried = at.closest(".grip");
    const writing = !!busy({ target: at }) && !(form && form.contains(at)) && !at.closest("dialog, .menu");
    const inStrip = rows.some((s) => s.contains(at)), grid = !inStrip && !!(item || all[0])?.closest(".catalog");
    const show = {
      move: !carried && (all.length > 0 || !!feed),
      carry: !!carried,
      m: !carried && !!handle(item),
      side: grid || rows.length > 0,
      Enter: !carried && (inStrip || !!feed || !!item && !!(link(item) || field(item))),
      r: threadPosts ? !!form && !form.hidden : feed ? !!document.querySelector(".feed-reply") : !!threadOf(item),
    };
    document.querySelectorAll(".keys [data-hint]").forEach((h) => {
      const name = h.dataset.hint;
      h.hidden = name === "back" ? !writing && !carried : writing || name in show && !show[name];
      if (name === "side") h.lastElementChild.textContent = grid ? h.dataset.grid : (inStrip ? at.closest(".quick") : rows[rows.length - 1]?.matches(".quick")) ? h.dataset.boards : h.dataset.tabs;
    });
  }
  let soon = 0;
  const hintsSoon = () => {
    clearTimeout(soon);
    soon = setTimeout(hints);
  };
  document.addEventListener("focusin", hintsSoon);
  document.addEventListener("focusout", hintsSoon);
  if (threadPosts) new MutationObserver(hintsSoon).observe(threadPosts, { childList: true });

  // What is selected when the page opens.
  if (list) {
    const fromHash = () => {
      const post = /^#p\d+$/.test(location.hash) && document.querySelector(location.hash);
      if (post && post.matches("#posts > .post")) select(post);
    };
    addEventListener("hashchange", fromHash);
    const first = list.querySelector(".item");
    if (list === threadPosts) fromHash();
    else if (matchMedia("(hover: hover)").matches) select(first);
    else markBoard(first);
  }
  hints();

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
