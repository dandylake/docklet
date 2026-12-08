// Docklet's service worker. It makes the app installable and, when the server can't be
// reached, shows a "Can't reach Docklet" page instead of the browser's error. It caches
// nothing else: the API and the app's pages always come from the server, so nothing
// stale or private is ever kept on the device.
const CACHE = 'docklet-offline-v1';
const OFFLINE = '/offline.html';
const OFFLINE_FILES = [OFFLINE, '/favicon.svg'];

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
  if (req.method === 'GET' && url.pathname === '/favicon.svg') {
    event.respondWith(fetch(req).catch(() => caches.match('/favicon.svg')));
    return;
  }
  // Downloads and file previews under /api are navigations too: leave them alone.
  if (req.mode !== 'navigate' || url.pathname.startsWith('/api/')) return;
  event.respondWith(fetch(req).catch(() => caches.match(OFFLINE)));
});
