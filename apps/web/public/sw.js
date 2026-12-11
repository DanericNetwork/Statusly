// Statusly's service worker. It shows push notifications and opens the page
// one points to when it is clicked; lib/push.ts registers it. It caches
// nothing on purpose: no fetch handler and no Cache API, so every page and
// API answer still comes from the server and stays current.

const FALLBACK_TITLE = "Statusly";
const ICON = "/icons/icon-192.png";

// A new version takes over at once, instead of waiting until every tab with
// the old one is closed.
self.addEventListener("install", () => {
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});

// The backend sends JSON: {"title", "body", "url", "tag"}. A push without
// readable data still shows a notification, because the subscription
// promises that every push is shown (userVisibleOnly).
function readPayload(data) {
  try {
    const payload = data ? data.json() : null;
    return payload && typeof payload === "object" ? payload : {};
  } catch {
    return {};
  }
}

const text = (value) => (typeof value === "string" ? value : "");

self.addEventListener("push", (event) => {
  const payload = readPayload(event.data);
  const tag = text(payload.tag);
  event.waitUntil(
    self.registration.showNotification(text(payload.title) || FALLBACK_TITLE, {
      body: text(payload.body),
      // A newer alert for the same monitor replaces the older one, and
      // still makes a sound.
      tag,
      renotify: tag !== "",
      data: { url: text(payload.url) },
      icon: ICON,
    }),
  );
});

// Only pages of this site are opened; anything else opens the home page.
function sameOriginUrl(raw) {
  try {
    const url = new URL(raw || "/", self.location.origin);
    if (url.origin === self.location.origin) return url.href;
  } catch {
    // An invalid URL falls through to the home page.
  }
  return new URL("/", self.location.origin).href;
}

// Shows the page in a Statusly window that is already open, or opens one.
async function openPage(url) {
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  const open = windows.find((client) => new URL(client.url).origin === self.location.origin);
  if (open) {
    try {
      await open.focus();
      await open.navigate(url);
      return;
    } catch {
      // A window this worker doesn't control can't be navigated.
    }
  }
  await self.clients.openWindow(url);
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(openPage(sameOriginUrl(event.notification.data && event.notification.data.url)));
});
