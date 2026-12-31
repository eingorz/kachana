"use strict";
(() => {
  const page = document.querySelector('meta[name="push"]').dataset;
  const can = "serviceWorker" in navigator && window.isSecureContext;
  const canPush = can && "PushManager" in window && "Notification" in window;
  // Remembers for whom notifications were turned on in this browser, so they
  // come back after the next login of the same person, and of nobody else.
  const owner = {
    get: () => { try { return localStorage.getItem("push-user"); } catch { return null; } },
    set: (v) => { try { v ? localStorage.setItem("push-user", v) : localStorage.removeItem("push-user"); } catch { /* private mode */ } },
  };
  const synced = {
    get: () => { try { return sessionStorage.getItem("push-synced"); } catch { return null; } },
    set: (v) => { try { sessionStorage.setItem("push-synced", v); } catch { /* private mode */ } },
  };

  const post = async (path, fields = {}) => {
    const res = await fetch(path, {
      method: "POST",
      body: new URLSearchParams({ csrf: page.csrf, ...fields }),
      redirect: "error",
    });
    if (!res.ok) throw new Error(path + ": " + res.status);
  };

  const base64 = (buf) =>
    btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const bytes = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

  const current = async () => {
    const reg = await navigator.serviceWorker.getRegistration("/");
    return reg && reg.pushManager ? reg.pushManager.getSubscription() : null;
  };

  // Subscribes the browser and tells the server.
  const subscribe = async () => {
    const reg = await navigator.serviceWorker.ready;
    let sub = await reg.pushManager.getSubscription();
    const key = sub && sub.options.applicationServerKey;
    if (key && base64(key) !== page.key) {
      await sub.unsubscribe();
      sub = null;
    }
    sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(page.key) });
    try {
      await post("/push/subscribe", {
        endpoint: sub.endpoint, p256dh: base64(sub.getKey("p256dh")), auth: base64(sub.getKey("auth")),
      });
    } catch (err) {
      await sub.unsubscribe();
      throw err;
    }
    owner.set(page.user);
    synced.set(page.csrf);
  };

  // Cancels the subscription in the browser and hides what it has shown.
  const cancel = async () => {
    const reg = await navigator.serviceWorker.getRegistration("/");
    if (!reg) return;
    if (reg.getNotifications) for (const n of await reg.getNotifications()) n.close();
    const sub = await current();
    if (sub) await sub.unsubscribe();
  };

  const box = document.getElementById("push");
  const show = (state) => {
    for (const el of box ? box.querySelectorAll("[data-push]") : []) el.hidden = el.dataset.push !== state;
  };
  const note = (name) => {
    for (const el of box ? box.querySelectorAll("[data-push-note]") : []) el.hidden = el.dataset.pushNote !== name;
  };

  const detect = async () => {
    const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) ||
      (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
    const installed = navigator.standalone === true || matchMedia("(display-mode: standalone)").matches;
    if (ios && !installed) return "ioshome";
    if (!canPush) return ios ? "iosversion" : "nopush";
    if (Notification.permission === "denied") return "denied";
    return Notification.permission === "granted" && owner.get() === page.user && (await current()) ? "on" : "off";
  };

  const actions = {
    enable: async () => {
      // Has to come first: Safari wants it directly in the click.
      if ((await Notification.requestPermission()) === "granted") await subscribe();
    },
    disable: async () => {
      const sub = await current();
      owner.set(null);
      if (sub) await Promise.allSettled([post("/push/unsubscribe", { endpoint: sub.endpoint }), cancel()]);
    },
    test: async () => {
      await post("/push/test");
      note("sent");
    },
  };

  const start = async () => {
    if (can) {
      try {
        await navigator.serviceWorker.register("/sw.js", { scope: "/", updateViaCache: "none" });
      } catch (err) {
        console.warn("service worker:", err);
      }
    }
    if (canPush) {
      try {
        if (!page.user || (owner.get() && owner.get() !== page.user)) {
          await cancel();
          if (page.user) owner.set(null);
        } else if (owner.get() && Notification.permission === "granted" && synced.get() !== page.csrf) {
          await subscribe();
        }
      } catch (err) {
        console.warn("push:", err);
      }
    }
    if (box) show(await detect());
  };

  if (box) {
    box.addEventListener("click", async (e) => {
      const button = e.target.closest("[data-push-do]");
      if (!button) return;
      note("");
      button.disabled = true;
      try {
        await actions[button.dataset.pushDo]();
      } catch (err) {
        console.warn("push:", err);
        note("error");
      }
      button.disabled = false;
      show(await detect());
    });
  }

  // The server forgets the subscription together with the session; this also
  // removes it from the browser. A slow push service must not block logout.
  document.addEventListener("submit", (e) => {
    const form = e.target;
    if (!canPush || e.defaultPrevented || form.getAttribute("action") !== "/logout") return;
    e.preventDefault();
    owner.set(null);
    const wait = new Promise((done) => setTimeout(done, 2000));
    Promise.race([cancel().catch(() => {}), wait]).then(() => form.submit());
  });

  start();
})();
