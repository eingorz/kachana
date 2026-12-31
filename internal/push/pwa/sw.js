"use strict";
// Pages and uploads need a login, so they are never cached. The cache holds
// only the offline page and its stylesheet, both the same for everyone.
const config = /*CONFIG*/ null;

self.addEventListener("install", (e) => {
  e.waitUntil((async () => {
    const cache = await caches.open(config.cache);
    await cache.addAll(config.files.map((f) => new Request(f, { cache: "reload", credentials: "omit" })));
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", (e) => {
  e.waitUntil((async () => {
    for (const name of await caches.keys()) {
      if (name.startsWith("offline-") && name !== config.cache) await caches.delete(name);
    }
    await self.clients.claim();
  })());
});

self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== "GET" || url.origin !== self.location.origin) return;
  if (e.request.mode === "navigate") {
    e.respondWith(fetch(e.request).catch(async () => (await caches.match(config.page)) || Response.error()));
  } else if (config.files.includes(url.pathname + url.search)) {
    e.respondWith(fetch(e.request).catch(async () => (await caches.match(e.request.url)) || Response.error()));
  }
});

self.addEventListener("push", (e) => {
  let m = {};
  try {
    m = e.data.json();
  } catch {
    // Browsers require a visible notification for every push.
  }
  e.waitUntil(self.registration.showNotification(m.title || config.title, {
    body: m.body || (m.title ? "" : config.message),
    icon: m.icon || config.icon,
    badge: m.badge || config.badge || undefined,
    tag: m.tag || "general",
    data: { url: m.url || "/" },
  }));
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  let url = new URL("/", self.location.origin);
  try {
    const to = new URL(e.notification.data.url, self.location.origin);
    if (to.origin === self.location.origin) url = to;
  } catch {
    // Keep the home page.
  }
  e.waitUntil((async () => {
    const open = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    // Reuse a window already on that page; another one may hold a draft.
    for (const c of open) {
      const at = new URL(c.url);
      if (at.pathname !== url.pathname || at.search !== url.search) continue;
      try {
        await c.focus();
        await c.navigate(url.href);
        return;
      } catch {
        break;
      }
    }
    await self.clients.openWindow(url.href);
  })());
});
