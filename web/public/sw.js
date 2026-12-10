// Docklet's service worker. It makes the app installable and, when the server can't be
// reached, shows a "Can't reach Docklet" page instead of the browser's error. It caches
// nothing else: the API and the app's pages always come from the server, so nothing
// stale or private is ever kept on the device. It also shows alerts that arrive by
// push, and opens what an alert is about when it's tapped.
const CACHE = 'docklet-offline-v2';
const OFFLINE = '/offline.html';
const OFFLINE_FILES = [OFFLINE, '/favicon.png'];

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(OFFLINE_FILES)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  // The offline page's own icon, served from the cache when the server is away.
  if (req.method === 'GET' && url.pathname === '/favicon.png') {
    event.respondWith(fetch(req).catch(() => caches.match('/favicon.png')));
    return;
  }
  // Downloads and file previews under /api are navigations too: leave them alone.
  if (req.mode !== 'navigate' || url.pathname.startsWith('/api/')) return;
  event.respondWith(fetch(req).catch(() => caches.match(OFFLINE)));
});

// An alert from Docklet: {title, body, url, tag, priority}.
self.addEventListener('push', (event) => {
  let a = {};
  try {
    a = event.data ? event.data.json() : {};
  } catch {
    a = { title: 'Docklet', body: event.data ? event.data.text() : '' };
  }
  event.waitUntil(
    self.registration.showNotification(a.title || 'Docklet', {
      body: a.body || '',
      // No large icon: Android already shows the app's icon in the alert's header, and
      // a large one adds a second copy on the right. The badge is the status bar's small
      // icon, which Android draws from the image's transparency alone, so it is the
      // bare whale on a clear background, not the app icon's tile (a white square).
      badge: '/icons/badge-96.png',
      tag: a.tag || undefined,
      renotify: !!a.tag,
      requireInteraction: a.priority === 'critical',
      data: { url: a.url || '/' },
    }),
  );
});

// Tapping an alert opens the container, host or page it's about, in an open Docklet
// window when there is one.
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const url = new URL(event.notification.data?.url || '/', self.location.origin);
  if (url.origin !== self.location.origin) return;
  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((wins) => {
      const win = wins.find((w) => new URL(w.url).origin === url.origin);
      if (win) return win.focus().then((w) => (w || win).navigate(url.href));
      return self.clients.openWindow(url.href);
    }),
  );
});
