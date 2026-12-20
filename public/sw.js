/*
 * The app's service worker (X5): makes the app installable, shows an offline page, and shows push notifications.
 * Served by GET /sw.js (handlers/pwa) with no-cache and __BUILD_VERSION__ replaced by the build's manifest hash, so
 * every deploy is a new worker that the page offers to reload into (resources/js/utils/pwaUpdater.ts).
 *
 * Nothing but files that never change is cached: pages, Inertia visits, the data gateway, the JSON endpoints and the
 * websockets always go to the network, so no one ever sees stale plans or lists.
 */
const VERSION = "__BUILD_VERSION__";
const CACHE_PREFIX = "meal-planner-";
// Hashed build files (/build/assets/app-[hash].js) and icons: the same URL is always the same bytes.
const STATIC_CACHE = `${CACHE_PREFIX}static-${VERSION}`;
const OFFLINE_URL = "/offline.html";
const PRECACHE_URLS = [OFFLINE_URL, "/icons/icon-192.png", "/favicon.ico"];
const CACHE_FIRST_PREFIXES = ["/build/assets/", "/icons/"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    (async () => {
      const cache = await caches.open(STATIC_CACHE);
      await cache.addAll(PRECACHE_URLS.map((url) => new Request(url, { cache: "reload" })));
      // The first worker takes over at once. A later one waits until the person chooses to reload (the page sends
      // SKIP_WAITING), so a page is never switched to new code in the middle of a change.
      if (!self.registration.active) {
        await self.skipWaiting();
      }
    })(),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys();
      await Promise.all(
        names.filter((name) => name.startsWith(CACHE_PREFIX) && name !== STATIC_CACHE).map((name) => caches.delete(name)),
      );
      await self.clients.claim();
    })(),
  );
});

self.addEventListener("message", (event) => {
  if (event.data && event.data.type === "SKIP_WAITING") {
    self.skipWaiting();
  }
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  if (request.method !== "GET") {
    return;
  }
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) {
    return;
  }

  if (request.mode === "navigate") {
    event.respondWith(fetch(request).catch(() => offlinePage()));
    return;
  }

  if (CACHE_FIRST_PREFIXES.some((prefix) => url.pathname.startsWith(prefix))) {
    event.respondWith(cacheFirst(request));
  }
  // Everything else is the browser's own request, straight to the network.
});

async function offlinePage() {
  const cached = await caches.match(OFFLINE_URL);
  return cached || new Response("Offline", { status: 503, headers: { "Content-Type": "text/plain; charset=utf-8" } });
}

async function cacheFirst(request) {
  const cache = await caches.open(STATIC_CACHE);
  const cached = await cache.match(request);
  if (cached) {
    return cached;
  }
  const response = await fetch(request);
  if (response.ok) {
    await cache.put(request, response.clone());
  }
  return response;
}

// A push from the server (push/push.go): { title, body, url, tag }.
self.addEventListener("push", (event) => {
  let message;
  try {
    message = event.data ? event.data.json() : {};
  } catch {
    message = {};
  }
  const title = message.title || "Meal Planner";
  event.waitUntil(
    self.registration.showNotification(title, {
      body: message.body || "",
      icon: "/icons/icon-192.png",
      badge: "/icons/icon-192.png",
      tag: message.tag,
      data: { url: sameOriginPath(message.url) },
    }),
  );
});

// A tap opens the page the push is about, in an open window of the app when there is one.
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const url = new URL(sameOriginPath(event.notification.data && event.notification.data.url), self.location.origin).href;
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      const open = windows.find((client) => new URL(client.url).origin === self.location.origin);
      if (open) {
        await open.focus();
        return open.navigate(url);
      }
      return self.clients.openWindow(url);
    })(),
  );
});

// Only a path on this site: a push can never send a tap elsewhere.
function sameOriginPath(path) {
  return typeof path === "string" && path.startsWith("/") && !path.startsWith("//") ? path : "/";
}
