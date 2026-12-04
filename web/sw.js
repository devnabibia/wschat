const CACHE = "wschat-shell-v1";
const SHELL = ["/", "/manifest.webmanifest", "/icons/wschat.svg", "/js/theme.js", "/js/demo.js", "/js/features.js"];
self.addEventListener("install", event => {
  event.waitUntil(caches.open(CACHE).then(cache => cache.addAll(SHELL)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(key => key !== CACHE).map(key => caches.delete(key)))).then(() => self.clients.claim()));
});
self.addEventListener("fetch", event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== "GET" || url.origin !== self.location.origin || url.pathname.startsWith("/api/") || url.pathname === "/ws") return;
  event.respondWith(fetch(request).then(response => {
    if (response.ok && (request.mode === "navigate" || SHELL.includes(url.pathname))) {
      const copy = response.clone();
      caches.open(CACHE).then(cache => cache.put(request, copy));
    }
    return response;
  }).catch(() => caches.match(request).then(cached => cached || caches.match("/"))));
});


self.addEventListener("push", event => {
  let payload = {};
  try { payload = event.data ? event.data.json() : {}; }
  catch { payload = { body: event.data ? event.data.text() : "You have a new message." }; }
  const title = typeof payload.title === "string" ? payload.title : "WSChat";
  const options = {
    body: typeof payload.body === "string" ? payload.body : "You have a new notification.",
    icon: "/icons/wschat.svg",
    badge: "/icons/wschat.svg",
    data: { url: typeof payload.url === "string" ? payload.url : "/" },
    tag: typeof payload.tag === "string" ? payload.tag : "wschat-message"
  };
  event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener("notificationclick", event => {
  event.notification.close();
  event.waitUntil((async () => {
    let target = "/";
    try {
      const candidate = new URL(event.notification.data && event.notification.data.url || "/", self.location.origin);
      if (candidate.origin === self.location.origin) target = candidate.href;
    } catch {}
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    for (const client of windows) {
      if (client.url.startsWith(self.location.origin) && "focus" in client) {
        await client.focus();
        if ("navigate" in client) await client.navigate(target);
        return;
      }
    }
    if (self.clients.openWindow) await self.clients.openWindow(target);
  })());
});
