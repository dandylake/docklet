// A small history router: the current path and query as signals, link clicks
// intercepted globally, and pattern matching with :params.
import { signal, computed } from '@preact/signals';

export const location$ = signal({ path: window.location.pathname, search: window.location.search });
export const path = computed(() => location$.value.path);
export const query = computed(() => new URLSearchParams(location$.value.search));

function sync() {
  location$.value = { path: window.location.pathname, search: window.location.search };
}

/**
 * A page with unsaved changes sets a guard. It gets the destination and returns
 * true to let the move happen; false keeps the page, and the guard may move later
 * with navigate(to, { force: true }).
 */
type LeaveGuard = (to: string) => boolean;
let guard: LeaveGuard | null = null;

export function setLeaveGuard(fn: LeaveGuard) {
  guard = fn;
  return () => {
    if (guard === fn) guard = null;
  };
}

export function navigate(to: string, opts: { replace?: boolean; state?: unknown; force?: boolean } = {}) {
  const url = new URL(to, window.location.origin);
  if (url.pathname + url.search === window.location.pathname + window.location.search) return;
  // Query changes (filters, tabs) stay on the page; only a new path asks.
  if (guard && !opts.force && url.pathname !== window.location.pathname && !guard(url.pathname + url.search + url.hash)) return;
  if (opts.replace) history.replaceState(opts.state ?? null, '', url.pathname + url.search + url.hash);
  else history.pushState(opts.state ?? null, '', url.pathname + url.search + url.hash);
  sync();
}

/** Updates query parameters in place (filters, tabs) without a history entry. */
export function setQuery(params: Record<string, string | null | undefined>) {
  const q = new URLSearchParams(window.location.search);
  for (const [k, v] of Object.entries(params)) {
    if (v == null || v === '') q.delete(k);
    else q.set(k, v);
  }
  const s = q.toString();
  history.replaceState(null, '', window.location.pathname + (s ? '?' + s : ''));
  sync();
}

/** Matches "/containers/:id/:tab?" against a path. */
export function match(pattern: string, p: string): Record<string, string> | null {
  const pp = pattern.split('/').filter(Boolean);
  const sp = p.split('/').filter(Boolean);
  const params: Record<string, string> = {};
  for (let i = 0; i < pp.length; i++) {
    const seg = pp[i];
    const optional = seg.endsWith('?');
    if (seg.startsWith(':')) {
      const name = seg.slice(1).replace(/\?$/, '');
      if (sp[i] === undefined) {
        if (optional) continue;
        return null;
      }
      params[name] = decodeURIComponent(sp[i]);
    } else if (seg !== sp[i]) {
      return null;
    }
  }
  return sp.length <= pp.length ? params : null;
}

let installed = false;
export function installRouter() {
  if (installed) return;
  installed = true;
  window.addEventListener('popstate', () => {
    const was = location$.value;
    const to = window.location.pathname + window.location.search;
    if (guard && window.location.pathname !== was.path && !guard(to)) {
      // Back or forward can't be cancelled: put the page's address back.
      history.pushState(null, '', was.path + was.search);
      return;
    }
    sync();
  });
  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = (e.target as Element).closest?.('a');
    if (!a || a.target || a.hasAttribute('download') || a.getAttribute('rel') === 'external') return;
    const href = a.getAttribute('href');
    if (!href || !href.startsWith('/') || href.startsWith('//') || href.startsWith('/api/')) return;
    e.preventDefault();
    navigate(href);
  });
}
