"use strict";

// People offered while an @mention is being written. The server picks them by
// name only, so the list says nothing about who writes in the thread.

{
  // The same start of a word as in internal/markup, so never inside an e-mail.
  const START = /(?:^|[\s("'„“,;:[])@([\p{Script=Latin}\d][\p{Script=Latin}\d_.-]{0,23}|)$/u;
  const NAME = /^[\p{Script=Latin}\d_.-]/u;

  const list = document.createElement("div");
  list.className = "people";
  list.id = "people";
  list.setAttribute("role", "listbox");
  list.hidden = true;
  const status = document.createElement("p");
  status.className = "sr";
  status.setAttribute("role", "status");

  const cache = new Map();
  let field = null, query = null, dismissed = null, choice = 0;

  const options = () => [...list.children];

  function close() {
    if (field) {
      field.removeAttribute("aria-activedescendant");
      field.setAttribute("aria-expanded", "false");
    }
    list.hidden = true;
    query = null;
    status.textContent = "";
  }

  // wanted returns what is written between the last @ and the cursor, or null.
  function wanted(t) {
    if (t.selectionStart !== t.selectionEnd || NAME.test(t.value.slice(t.selectionEnd))) return null;
    const m = t.value.slice(0, t.selectionStart).match(START);
    return m && { text: m[1], from: t.selectionStart - m[1].length };
  }

  function select(i) {
    const all = options();
    choice = (i + all.length) % all.length;
    all.forEach((o, k) => o.setAttribute("aria-selected", k === choice));
    all[choice].scrollIntoView({ block: "nearest" });
    field.setAttribute("aria-activedescendant", all[choice].id);
  }

  // caret finds where a position in the text is on the screen, with a copy of
  // the field that has the same shape.
  function caret(t, at) {
    const css = getComputedStyle(t), copy = document.createElement("div"), mark = document.createElement("span");
    for (const p of ["boxSizing", "width", "font", "letterSpacing", "lineHeight", "padding", "border", "tabSize"]) copy.style[p] = css[p];
    Object.assign(copy.style, { position: "absolute", visibility: "hidden", left: "0", top: "0", whiteSpace: "pre-wrap", overflowWrap: "break-word" });
    copy.textContent = t.value.slice(0, at);
    mark.textContent = t.value.slice(at) || ".";
    copy.append(mark);
    document.body.append(copy);
    const r = t.getBoundingClientRect(), line = parseFloat(css.lineHeight) || 20;
    const top = r.top + Math.min(Math.max(mark.offsetTop - t.scrollTop, 0), Math.max(r.height - line, 0));
    const spot = { left: r.left + mark.offsetLeft - t.scrollLeft, top, bottom: top + line };
    copy.remove();
    return spot;
  }

  // place keeps the list next to the cursor and inside what the keyboard of a
  // phone leaves free.
  function place(at) {
    const spot = caret(field, at);
    const view = window.visualViewport || { offsetLeft: 0, offsetTop: 0, width: innerWidth, height: innerHeight };
    const edge = 8, top = view.offsetTop + edge, bottom = view.offsetTop + view.height - edge;
    const below = bottom - spot.bottom - 4, above = spot.top - 4 - top;
    list.style.maxHeight = "";
    const up = list.offsetHeight > below && above > below;
    const height = Math.min(list.offsetHeight, Math.max(up ? above : below, 44));
    list.style.maxHeight = `${height}px`;
    list.style.top = `${up ? spot.top - 4 - height : spot.bottom + 4}px`;
    list.style.left = `${Math.max(view.offsetLeft + edge, Math.min(spot.left, view.offsetLeft + view.width - list.offsetWidth - edge))}px`;
  }

  async function update(t) {
    const w = wanted(t);
    if (!w || w.from === dismissed) {
      if (!w) dismissed = null;
      close();
      return;
    }
    dismissed = null;
    if (field !== t) {
      close();
      field = t;
      t.setAttribute("aria-autocomplete", "list");
      t.setAttribute("aria-controls", "people");
    }
    query = w.text;
    const key = w.text.toLowerCase();
    if (!cache.has(key)) {
      cache.set(key, fetch(`/people?q=${encodeURIComponent(key)}`).then((r) => {
        if (!r.ok || r.redirected) throw new Error(r.status);
        return r.text();
      }));
    }
    let html;
    try {
      html = await cache.get(key);
    } catch {
      cache.delete(key);
      if (query === w.text) close();
      return;
    }
    if (query !== w.text || field !== t || document.activeElement !== t) return; // typed on meanwhile
    const box = document.createElement("template");
    box.innerHTML = html;
    const found = box.content.querySelector("[data-people]");
    if (!found || !found.children.length) {
      close();
      query = w.text; // nothing to offer, which a reader should hear once
      status.textContent = found ? found.dataset.people : "";
      return;
    }
    // A dialog covers everything outside of it.
    const home = t.closest("dialog") || document.body;
    home.append(list, status);
    list.setAttribute("aria-label", found.getAttribute("aria-label"));
    status.textContent = found.dataset.people;
    list.replaceChildren(...found.children);
    list.hidden = false;
    t.setAttribute("aria-expanded", "true");
    place(w.from - 1);
    select(0);
  }

  function pick(option) {
    const w = wanted(field);
    if (!w) return close();
    const rest = field.value.slice(field.selectionStart);
    field.setRangeText(`${option.dataset.name}${/^\s/.test(rest) ? "" : " "}`, w.from, field.selectionStart, "end");
    if (/^\s/.test(rest)) field.selectionStart = field.selectionEnd = field.selectionStart + 1;
    close();
    field.focus();
    field.dispatchEvent(new Event("input", { bubbles: true }));
  }

  const written = (e) => e.target instanceof Element && e.target.matches(".compose textarea") ? e.target : null;
  document.addEventListener("input", (e) => { if (written(e) && !e.isComposing) update(e.target); });
  document.addEventListener("compositionend", (e) => { if (written(e)) update(e.target); });
  document.addEventListener("selectionchange", () => {
    if (list.hidden || !field) return;
    const w = wanted(field);
    if (!w || w.text !== query) close();
  });

  // First of all handlers, so that Enter does not send and Esc does not leave.
  document.addEventListener("keydown", (e) => {
    if (list.hidden || e.target !== field || e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "ArrowDown") select(choice + 1);
    else if (e.key === "ArrowUp") select(choice - 1);
    else if ((e.key === "Enter" || e.key === "Tab") && !e.shiftKey) pick(options()[choice]);
    else if (e.key === "Escape") {
      dismissed = wanted(field)?.from ?? null;
      close();
    } else return;
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);

  // The field keeps the focus, and with it the keyboard of a phone.
  list.addEventListener("pointerdown", (e) => e.preventDefault());
  list.addEventListener("mousedown", (e) => e.preventDefault());
  list.addEventListener("click", (e) => {
    const option = e.target.closest("[role=option]");
    if (option) pick(option);
  });
  document.addEventListener("focusout", (e) => { if (e.target === field) close(); });
  const follow = () => { if (!list.hidden) place(wanted(field).from - 1); };
  addEventListener("resize", follow);
  addEventListener("scroll", follow, { passive: true });
  if (window.visualViewport) {
    visualViewport.addEventListener("resize", follow);
    visualViewport.addEventListener("scroll", follow);
  }
}
