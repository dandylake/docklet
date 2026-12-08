// Registers the service worker (web/public/sw.js) that makes Docklet installable as an
// app and shows an offline page when the server can't be reached. Production builds
// only: in dev, Vite serves the UI and a worker would only get in the way.
export function registerServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return;
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {
      // Plain http on a LAN address isn't a secure context: the browser refuses, and the
      // app works as before, just without install and the offline page.
    });
  });
}
