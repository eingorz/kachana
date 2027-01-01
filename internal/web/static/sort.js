"use strict";

// Lists whose order is changed by dragging a handle, or with the arrows while
// the handle has the focus. Without this file each item has two buttons, and
// every form below works as an ordinary page. A list with an address saves the
// order at once; the one in the first setup is a part of a form.
//
// An order is a text such as "c1 b4 b2 c3", see internal/store/order.go.

document.querySelectorAll("[data-sorter]").forEach((box) => {
  const url = box.dataset.sorter;
  const list = box.querySelector("[data-list]");
  const bar = box.querySelector(".sort-status");
  const [told, read] = [bar.querySelector("[role=status]"), bar.querySelector(".sr")];
  const undo = bar.querySelector("[data-undo]");
  const texts = bar.dataset, hint = told.textContent;
  box.classList.add("js");
  bar.hidden = false;

  const now = () => [...list.querySelectorAll("[data-item]")].map((e) => e.dataset.item).join(" ");
  const find = (item) => list.querySelector(`[data-item="${CSS.escape(item || "-")}"]`);
  const isCategory = (e) => e.dataset.item[0] === "c";
  const nameOf = (e) => {
    const field = e.querySelector("input[name^=name], input[name^=category]");
    const shown = isCategory(e) ? e.querySelector(".head input:not([type=hidden])") : e.querySelector("summary b") || field;
    return shown ? shown.value || shown.textContent || "" : "";
  };
  const fill = (text, ...args) => text.replace(/%s/g, () => args.shift());

  function say(text, { bad = false, back = null } = {}) {
    told.textContent = text;
    told.classList.toggle("error", bad);
    undo.hidden = !back;
    undo.onclick = back;
  }

  // The new place, for readers of the screen.
  function announce(item) {
    const all = [...item.parentElement.children].filter((e) => e.dataset.item);
    const group = !isCategory(item) && item.closest(".cat");
    read.textContent = fill(texts.at, nameOf(item), all.indexOf(item) + 1, all.length) + (group ? `, ${fill(texts.in, nameOf(group))}` : "");
  }

  // Puts the items into an order without reading them from the server again.
  function arrange(order) {
    const focus = document.activeElement;
    let rows = list.querySelector("[data-rows]");
    for (const e of order.split(" ").map(find)) {
      if (!e) continue;
      if (isCategory(e)) {
        e.parentElement.append(e);
        rows = e.querySelector("[data-rows]");
      } else {
        rows.append(e);
      }
    }
    if (list.contains(focus)) focus.focus({ preventScroll: true });
  }

  // Talking to the server

  const parse = async (r) => new DOMParser().parseFromString(await r.text(), "text/html");
  const listOf = (page) => page && page.querySelector("[data-sorter] [data-list]");
  async function post(to, body, keepalive = false) {
    const r = await fetch(to, { method: "POST", body, keepalive }).catch(() => null);
    if (r && (r.status === 403 || new URL(r.url).pathname === "/login")) location.reload();
    return { ok: !!r && r.ok, page: r && await parse(r).catch(() => null) };
  }

  // Shows the list from a page of the server.
  function show(page) {
    if (drag) drag.stop(false);
    list.replaceChildren(...listOf(page).childNodes);
    top(page);
    sent = now();
  }
  function top(page) {
    const quick = document.querySelector(".quick"), fresh = page.querySelector(".quick");
    if (quick && fresh) quick.replaceChildren(...fresh.childNodes);
    document.querySelectorAll("main > .notice").forEach((n) => n.remove());
  }
  const textOf = (page, what) => {
    const e = page.querySelector(what);
    return e ? e.textContent : "";
  };

  // Changes of the order wait for each other. Each says what it began with, so
  // the server refuses one that does not fit the present list.
  let sent = now(), jobs = [], running = null;

  function save(moved, { text = texts.saved, back = true } = {}) {
    const order = now(), was = sent;
    if (!url || order === was) return;
    sent = order;
    jobs.push({ was, order, moved, text, back });
    if (!running) running = run().finally(() => { running = null; });
  }

  async function run() {
    while (jobs.length) {
      const { was, order, moved, text, back } = jobs.shift();
      const { ok, page } = await post(url, new URLSearchParams({ csrf: list.querySelector("[name=csrf]").value, was, order, moved }), true);
      if (ok && listOf(page)) {
        top(page);
        if (!jobs.length) {
          say(text, {
            back: back && (() => {
              arrange(was);
              const handle = find(moved);
              if (handle) handle.querySelector(".grip").focus();
              save(moved, { text: texts.undone, back: false });
            }),
          });
        }
        continue;
      }
      jobs = [];
      clearTimeout(wait);
      waiting = null;
      if (listOf(page)) {
        const error = textOf(page, "[data-list] .error, main .error");
        show(page);
        say(error || texts.failed, { bad: true });
        return;
      }
      // Nobody knows whether it was saved, so ask for the list.
      const again = await fetch(location.pathname).then((r) => (r.ok ? parse(r) : null)).catch(() => null);
      if (listOf(again)) show(again);
      else {
        arrange(was);
        sent = now();
      }
      say(texts.failed, { bad: true });
    }
  }

  // Forms in the list: the answer is the whole page, its list replaces this one.
  let busy = false;
  document.addEventListener("submit", async (e) => {
    const form = e.target, by = e.submitter;
    if (e.defaultPrevented) return;
    if (url ? !list.contains(form) : !(form.contains(list) && by && by.name)) return;
    e.preventDefault();
    if (busy) return;
    busy = true;
    const body = new URLSearchParams(new FormData(form, by));
    const near = form.closest("[data-item]"), item = near && near.dataset.item, adding = !!form.closest(".add"), renames = form.matches(".rename");
    flush();
    await running;
    const { ok, page } = await post(form.getAttribute("action"), body);
    busy = false;
    if (!listOf(page)) {
      say(texts.failed, { bad: true });
      return;
    }
    const error = !ok && textOf(page, "[data-list] .error, main .error");
    if (renames) {
      // Somebody may already be writing elsewhere.
      const field = form.elements.name;
      if (ok) field.defaultValue = field.value;
      else if (find(item) && page.querySelector(`[data-item="${item}"]`)) field.value = field.defaultValue;
      else show(page);
      top(page);
      say(ok ? textOf(page, "main > .notice") : error, { bad: !ok });
      return;
    }
    const notice = textOf(page, "main > .notice");
    show(page);
    if (url) say(ok ? notice : list.querySelector("details .error") ? hint : error, { bad: !ok && !list.querySelector("details .error") });
    const at = find(item), cats = list.querySelectorAll(".cat");
    const last = adding && !item ? cats[cats.length - 1] : adding ? at : null;
    const to = list.querySelector("[autofocus]") || (last ? last.querySelector(".add > summary") : at && (at.querySelector("summary") || at.querySelector(".grip")));
    if (to) to.focus();
  });

  list.addEventListener("change", (e) => {
    if (e.target.closest(".rename")) e.target.form.requestSubmit();
  });
  // What somebody opens gets the focus, on a phone without the keyboard.
  list.addEventListener("click", (e) => {
    const summary = e.target.closest("summary");
    if (!summary || summary.parentElement.open || matchMedia("(pointer: coarse)").matches) return;
    const field = summary.parentElement.querySelector("input:not([type=hidden])");
    setTimeout(() => field.focus());
  });
  list.addEventListener("click", (e) => {
    const cancel = e.target.closest("[data-cancel]");
    if (!cancel || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    const form = cancel.closest("form"), details = form.closest("details");
    form.reset();
    details.open = false;
    details.querySelector("summary").focus();
  });
  // A wrong field in closed settings could not be shown.
  list.addEventListener("invalid", (e) => {
    const closed = e.target.closest("details:not([open])");
    if (closed) closed.open = true;
  }, true);

  // The address follows the name until somebody changes it; slugFrom in
  // boards.go does the same.
  const odd = { "đ": "d", "ð": "d", "ħ": "h", "ı": "i", "ł": "l", "ŀ": "l", "ŋ": "n", "ø": "o", "ß": "s", "ŧ": "t" };
  const slug = (name) => name.toLowerCase().normalize("NFD").replace(/[đðħıłŀŋøßŧ]/g, (c) => odd[c]).replace(/[^a-z0-9]/g, "").slice(0, 12);
  list.addEventListener("input", (e) => {
    if (!e.target.matches("[data-title]")) return;
    const title = e.target, to = title.closest("form.board-form, .pick").querySelector("[data-slug]");
    if (to.value === "" || to.value === slug(title.dataset.was ?? title.defaultValue)) to.value = slug(title.value);
    title.dataset.was = title.value;
  });

  // Keyboard: a series of presses is saved as one move.

  let wait = 0, waiting = null;
  function flush() {
    clearTimeout(wait);
    const item = waiting;
    waiting = null;
    if (item) save(item);
  }

  // The neighbouring place of an item; a board goes over to the next category.
  function shift(item, down) {
    const beside = (e) => (down ? e.nextElementSibling : e.previousElementSibling);
    const to = beside(item);
    if (to) {
      if (down) to.after(item);
      else to.before(item);
      return true;
    }
    const group = !isCategory(item) && item.closest(".cat"), other = group && beside(group);
    if (!other) return false;
    const rows = other.querySelector("[data-rows]");
    if (down) rows.prepend(item);
    else rows.append(item);
    return true;
  }

  list.addEventListener("keydown", (e) => {
    const grip = e.target.closest(".grip");
    if (!grip || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    e.preventDefault(); // keys.js leaves it alone then
    if (drag) return;
    const item = grip.closest("[data-item]");
    if (waiting && waiting !== item.dataset.item) flush();
    if (shift(item, e.key === "ArrowDown")) {
      grip.focus({ preventScroll: true });
      (isCategory(item) ? item.querySelector(".head") : item).scrollIntoView({ block: "nearest" });
      if (url) {
        waiting = item.dataset.item;
        clearTimeout(wait);
        wait = setTimeout(flush, 500);
      }
    }
    announce(item);
  });
  list.addEventListener("focusout", (e) => {
    // Moving the item takes the focus away for a moment.
    if (waiting) setTimeout(() => { if (!document.activeElement.closest(".grip")) flush(); });
  });
  addEventListener("pagehide", () => {
    if (!waiting && !jobs.length) return;
    const order = now(), was = jobs.length ? jobs[0].was : sent;
    fetch(url, { method: "POST", keepalive: true, body: new URLSearchParams({ csrf: list.querySelector("[name=csrf]").value, was, order, moved: waiting || "" }) });
    waiting = null;
    jobs = [];
  });

  // Dragging with a mouse, a finger or a pen

  let drag = null;

  function begin(item, x, y, pointer) {
    const was = now(), category = isCategory(item);
    let on = false, frame = 0;

    // Forms close and, with a category, boards too. The item stays under the
    // pointer, if need be with an empty place above the list.
    const keep = (change) => {
      const before = item.getBoundingClientRect().top;
      change();
      scrollBy(0, item.getBoundingClientRect().top - before);
      return item.getBoundingClientRect().top - before;
    };
    function start() {
      on = true;
      const off = keep(() => {
        box.classList.add("sorting");
        if (category) box.classList.add("sorting-heads");
        item.classList.add("drag");
      });
      if (off < 0) list.style.paddingTop = `${-off}px`;
      frame = requestAnimationFrame(roll);
    }
    function put() {
      const after = (all) => all.find((e) => {
        const r = e.getBoundingClientRect();
        return e !== item && e.dataset.item && y < r.top + r.height / 2;
      }) || null;
      let into = item.parentElement;
      if (!category) {
        const places = [...list.querySelectorAll("[data-rows]")];
        into = places.filter((p) => (p.closest(".cat") || p).getBoundingClientRect().top <= y).pop() || places[0];
      }
      const next = after([...into.children]);
      const present = item.parentElement === into ? item.nextElementSibling : undefined;
      if (present !== next && !(next === null && present && !present.dataset.item)) {
        if (next) next.before(item);
        else {
          const last = [...into.children].filter((e) => e !== item && e.dataset.item).pop();
          if (last) last.after(item);
          else into.prepend(item);
        }
      }
    }
    // At the edges the page moves.
    function roll() {
      const css = getComputedStyle(document.body), edge = 56;
      const from = (parseFloat(css.getPropertyValue("--bar")) || 0) + edge;
      const to = innerHeight - (parseFloat(css.getPropertyValue("--keys")) || 0) - edge;
      const by = y < from ? y - from : y > to ? y - to : 0;
      if (by) {
        scrollBy({ top: Math.max(-16, Math.min(16, by / 3)), behavior: "instant" });
        put();
      }
      frame = requestAnimationFrame(roll);
    }
    const move = (e) => {
      if (e.pointerId !== pointer) return;
      ({ clientY: y } = e);
      if (!on && Math.hypot(e.clientX - x, y - startY) < 4) return;
      if (!on) start();
      put();
    };
    const startY = y;
    const up = (e) => { if (e.pointerId === pointer) stop(true); };
    const lost = (e) => { if (e.pointerId === pointer) stop(false); };
    const escape = (e) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopImmediatePropagation();
      stop(false);
    };
    function stop(good) {
      drag = null;
      cancelAnimationFrame(frame);
      removeEventListener("pointermove", move);
      removeEventListener("pointerup", up);
      removeEventListener("pointercancel", lost);
      removeEventListener("keydown", escape, true);
      if (!on) return;
      if (!good) arrange(was);
      keep(() => {
        list.style.paddingTop = "";
        box.classList.remove("sorting", "sorting-heads");
        item.classList.remove("drag");
      });
      if (now() === was) return;
      announce(item);
      save(item.dataset.item);
    }
    addEventListener("pointermove", move);
    addEventListener("pointerup", up);
    addEventListener("pointercancel", lost);
    addEventListener("keydown", escape, true);
    return { stop };
  }

  list.addEventListener("pointerdown", (e) => {
    const grip = e.target.closest(".grip");
    if (!grip || e.button || !e.isPrimary || drag) return;
    e.preventDefault(); // no selecting of text
    flush();
    grip.focus({ preventScroll: true });
    // The list stays in the page while its items move, so it gets the events.
    list.setPointerCapture(e.pointerId);
    drag = begin(grip.closest("[data-item]"), e.clientX, e.clientY, e.pointerId);
  });
});
