// Shows notifications and opens the launcher. It handles no requests and
// stores nothing: discovery, keys, offers and product data are never cached.
// The browser already decrypted the payload; nothing in it is executed.
self.addEventListener("install", () => self.skipWaiting());

const text = (value, limit) => typeof value === "string" ? value.slice(0, limit) : "";

self.addEventListener("push", event => {
  let data = {};
  try {data = event.data?.json() ?? {};} catch {/* shown without details */}
  const tag = text(data.tag, 80) || "notification";
  const group = text(data.group, 80);
  event.waitUntil((async () => {
    await self.registration.showNotification(text(data.title, 120) || "Connect", {
      body: text(data.body, 300), icon: "/assets/icon-192.png", badge: "/assets/icon-192.png",
      tag, data: {route: text(data.url, 512), group},
    });
    if (!group) return;
    // A newer request of the same origin retires the previous one.
    for (const shown of await self.registration.getNotifications()) {
      if (shown.data?.group === group && shown.tag !== tag) shown.close();
    }
  })());
});

self.addEventListener("notificationclick", event => {
  event.notification.close();
  // The machine is the scope this worker was registered for, not a claim of
  // the payload. The launcher finds its current address.
  const machine = new URL(self.registration.scope).pathname.split("/")[2];
  const route = event.notification.data?.route || "/";
  event.waitUntil(self.clients.openWindow("/#open=" + machine + "&route=" + encodeURIComponent(route)));
});
