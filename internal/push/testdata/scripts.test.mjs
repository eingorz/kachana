// Runs sw.js and push.js in a sandbox with a fake browser. Started by
// TestScripts, which passes the finished service worker in $SW.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const origin = "https://duck.example";
const wait = (ms = 20) => new Promise((r) => setTimeout(r, ms));

function worker({ online = true, windows = [] } = {}) {
  const on = {}, stores = new Map(), shown = [], opened = [], fetched = [];
  const key = (r) => (typeof r === "string" ? new URL(r, origin).href : r.url);
  const caches = {
    open: async (n) => {
      if (!stores.has(n)) stores.set(n, new Map());
      return { addAll: async (rs) => { for (const r of rs) stores.get(n).set(key(r), { cached: key(r), credentials: r.credentials }); } };
    },
    keys: async () => [...stores.keys()],
    delete: async (n) => stores.delete(n),
    match: async (r) => { for (const s of stores.values()) if (s.has(key(r))) return s.get(key(r)); },
  };
  class Request { constructor(u, o = {}) { Object.assign(this, { method: "GET", mode: "cors" }, o, { url: new URL(u, origin).href }); } }
  const self = {
    location: { origin }, skipWaiting: async () => {}, addEventListener: (t, f) => { on[t] = f; },
    registration: { showNotification: async (title, o) => { shown.push({ title, ...o }); } },
    clients: { claim: async () => {}, matchAll: async () => windows, openWindow: async (u) => { opened.push(u); } },
  };
  const net = { online };
  vm.runInNewContext(process.env.SW, {
    self, caches, Request, URL, console, Response: { error: () => "error" },
    fetch: async (r) => { fetched.push(r.url); if (!net.online) throw new TypeError("offline"); return "network"; },
  });
  const fire = async (type, props = {}) => {
    let work, answer;
    on[type]({ ...props, waitUntil: (p) => { work = p; }, respondWith: (p) => { answer = p; } });
    await work;
    return answer;
  };
  return { fire, stores, shown, opened, fetched, net, Request };
}

test("caches nothing but the offline page and its stylesheet", async () => {
  const w = worker();
  w.stores.set("offline-old", new Map());
  await w.fire("install");
  await w.fire("activate");
  assert.equal(w.stores.size, 1);
  const [files] = w.stores.values();
  assert.deepEqual([...files.keys()].map((u) => new URL(u).pathname), ["/offline", "/pwa/offline.css"]);
  for (const f of files.values()) assert.equal(f.credentials, "omit");

  const page = new w.Request("/t/1", { mode: "navigate" });
  assert.equal(await w.fire("fetch", { request: page }), "network");
  assert.equal(files.size, 2);
  w.net.online = false;
  assert.equal((await w.fire("fetch", { request: page })).cached, origin + "/offline");
  for (const r of [new w.Request("/file/abc"), new w.Request("/t/1", { mode: "navigate", method: "POST" }), new w.Request("https://other.example/", { mode: "navigate" })]) {
    assert.equal(await w.fire("fetch", { request: r }), undefined);
  }
});

test("shows a notification for every push", async () => {
  const w = worker();
  await w.fire("push", { data: { json: () => ({ title: "T", body: "B", url: "/t/1#p2", tag: "p2" }) } });
  await w.fire("push", { data: null });
  assert.equal(w.shown[0].title, "T");
  assert.equal(w.shown[0].tag, "p2");
  assert.equal(w.shown[0].data.url, "/t/1#p2");
  assert.equal(w.shown[1].title, "Rybník");
  assert.ok(w.shown[1].body);
});

test("click opens only pages of this site", async () => {
  const click = async (w, url) => {
    let closed = false;
    await w.fire("notificationclick", { notification: { data: { url }, close: () => { closed = true; } } });
    assert.ok(closed);
  };
  const w = worker();
  for (const u of ["/t/1#p2", "https://evil.example/x", "//evil.example/x", "javascript:alert(1)"]) await click(w, u);
  assert.deepEqual(w.opened, [origin + "/t/1#p2", origin + "/", origin + "/", origin + "/"]);

  const went = [];
  const win = (path) => ({ url: origin + path, focus: async () => {}, navigate: async (u) => { went.push(u); } });
  const v = worker({ windows: [win("/b/x"), win("/t/1")] });
  await click(v, "/t/1#p2");
  assert.deepEqual([went, v.opened], [[origin + "/t/1#p2"], []]);
});

const KEY = "AQID";
const states = ["on", "off", "denied", "nopush", "iosversion", "ioshome"];

async function page({ user = "1", owner = null, permission = "granted", subscribed = false, ua = "Linux", platform = "Linux",
  standalone, push = true, answer = "granted", postOK = true, subKey = [1, 2, 3], csrf = "tok" } = {}) {
  const posts = [], calls = [], handlers = {}, local = new Map(owner ? [["push-user", owner]] : []), session = new Map();
  let sub = null;
  const make = (key) => ({
    endpoint: "https://push.example/x", options: { applicationServerKey: new Uint8Array(key).buffer },
    getKey: () => new Uint8Array([255, 255]).buffer, unsubscribe: async () => { calls.push("unsubscribe"); sub = null; },
  });
  if (subscribed) sub = make(subKey);
  const reg = {
    pushManager: push ? {
      getSubscription: async () => sub,
      subscribe: async (o) => { calls.push("subscribe"); assert.ok(o.userVisibleOnly); return (sub = make(o.applicationServerKey)); },
    } : undefined,
    getNotifications: async () => [{ close: () => calls.push("close") }],
  };
  const storage = (m) => ({ getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) });
  const els = states.map((s) => ({ dataset: { push: s }, hidden: true }));
  const notes = ["sent", "error"].map((s) => ({ dataset: { pushNote: s }, hidden: true }));
  const box = { querySelectorAll: (q) => (q === "[data-push]" ? els : notes), addEventListener: (_, f) => { handlers.click = f; } };
  const Notification = { permission, requestPermission: async () => (Notification.permission = answer) };
  const window = { isSecureContext: true, ...(push ? { PushManager: 1, Notification } : {}) };
  const context = {
    window, Notification, console: { warn() {} }, URLSearchParams, Uint8Array, Promise, setTimeout, btoa, atob, Error,
    navigator: { userAgent: ua, platform, standalone, maxTouchPoints: ua.includes("Mac") ? 5 : 0,
      serviceWorker: { register: async (u) => { calls.push("register " + u); return reg; }, ready: Promise.resolve(reg), getRegistration: async () => reg } },
    matchMedia: () => ({ matches: false }), localStorage: storage(local), sessionStorage: storage(session),
    fetch: async (path, o) => { posts.push([path, Object.fromEntries(o.body)]); return { ok: postOK, status: postOK ? 204 : 500 }; },
    document: {
      querySelector: () => ({ dataset: { user, csrf, key: KEY } }), getElementById: () => box,
      addEventListener: (_, f) => { handlers.submit = f; },
    },
  };
  vm.runInNewContext(readFileSync(new URL("../pwa/push.js", import.meta.url), "utf8"), context);
  await wait();
  const press = async (name) => {
    const b = { dataset: { pushDo: name } };
    await handlers.click({ target: { closest: () => b } });
  };
  return { posts, calls, local, handlers, press, sub: () => sub,
    state: () => els.filter((e) => !e.hidden).map((e) => e.dataset.push).join(), note: () => notes.filter((e) => !e.hidden).map((e) => e.dataset.pushNote).join() };
}

test("turning on, testing and turning off", async () => {
  const p = await page({ permission: "default" });
  assert.equal(p.state(), "off");
  assert.deepEqual(p.calls, ["register /sw.js"]);
  await p.press("enable");
  assert.equal(p.state(), "on");
  assert.deepEqual(p.posts, [["/push/subscribe", { csrf: "tok", endpoint: "https://push.example/x", p256dh: "__8", auth: "__8" }]]);
  await p.press("test");
  assert.equal(p.note(), "sent");
  await p.press("disable");
  assert.equal(p.state(), "off");
  assert.equal(p.posts.at(-1)[0], "/push/unsubscribe");
  assert.equal(p.sub(), null);
  assert.equal(p.local.size, 0);
});

test("refusal and failure", async () => {
  const denied = await page({ permission: "default", answer: "denied" });
  await denied.press("enable");
  assert.equal(denied.state(), "denied");
  const broken = await page({ permission: "default", postOK: false });
  await broken.press("enable");
  assert.deepEqual([broken.state(), broken.note(), broken.sub()], ["off", "error", null]);
});

test("iPhone is told to install the app first", async () => {
  const ua = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)";
  assert.equal((await page({ ua, push: false })).state(), "ioshome");
  assert.equal((await page({ ua, push: false, standalone: true })).state(), "iosversion");
  assert.equal((await page({ ua, standalone: true, permission: "default" })).state(), "off");
  assert.equal((await page({ ua: "Macintosh", platform: "MacIntel", push: false })).state(), "ioshome");
  assert.equal((await page({ push: false })).state(), "nopush");
});

test("a subscription follows its owner only", async () => {
  const signedOut = await page({ user: "", owner: "1", subscribed: true });
  assert.equal(signedOut.sub(), null);
  assert.ok(signedOut.calls.includes("close"));
  assert.deepEqual(signedOut.posts, []);

  const back = await page({ owner: "1" });
  assert.equal(back.state(), "on");
  assert.equal(back.posts[0][0], "/push/subscribe");

  const other = await page({ user: "2", owner: "1", subscribed: true });
  assert.deepEqual([other.sub(), other.state(), other.posts.length, other.local.size], [null, "off", 0, 0]);

  const newKey = await page({ owner: "1", subscribed: true, subKey: [9, 9, 9] });
  assert.deepEqual(newKey.calls.slice(1), ["unsubscribe", "subscribe"]);
});

test("logout cancels the subscription, then submits", async () => {
  const p = await page({ owner: "1", subscribed: true });
  let submitted = false, prevented = false;
  p.handlers.submit({
    target: { getAttribute: () => "/logout", submit: () => { submitted = p.sub() === null; } },
    preventDefault: () => { prevented = true; },
  });
  await wait();
  assert.ok(prevented && submitted);
  assert.equal(p.local.size, 0);
  p.handlers.submit({ target: { getAttribute: () => "/settings" }, preventDefault: () => assert.fail("other forms are left alone") });
});
