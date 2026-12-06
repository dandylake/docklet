// Loads a host list (containers, images, volumes, networks) and keeps it fresh:
// Docker events on events/{host} trigger a debounced refetch, and so does a
// stream resync, Docker coming back after being unreachable, or a remote host's
// agent linking up again (while it's away the panel answers with the last known list).
import { effect } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, get, hostPath } from './api';
import { live } from './stream';
import { hostById, isAway } from './hosts';

export interface HostList<T> {
  data: T | undefined;
  error: ApiError | undefined;
  reload: () => Promise<void>;
  /** Docker can't be reached on this host (from the list call or the host status). */
  unreachable: boolean;
}

export function useHostList<T>(host: string, path: string, eventTypes: string[], debounceMs = 250): HostList<T> {
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const seq = useRef(0);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  const reload = async () => {
    const mine = ++seq.current;
    try {
      const d = await get<T>(path);
      if (mine !== seq.current) return;
      setData(d);
      setError(undefined);
    } catch (e) {
      if (mine !== seq.current) return;
      setError(e as ApiError);
    }
  };

  useEffect(() => {
    setData(undefined);
    setError(undefined);
    reload();
    const soon = () => {
      clearTimeout(timer.current);
      timer.current = setTimeout(reload, debounceMs);
    };
    const offEvents = live.subscribe(`events/${host}`, (m) => {
      if (m.type === 'resync') return void reload();
      if (m.type === 'docker' && eventTypes.includes(m.data?.type)) soon();
    });
    let wasReachable = hostById(host)?.status.reachable ?? true;
    const offHost = live.subscribe(`host/${host}`, (m) => {
      if (m.type !== 'status') return;
      const now = !!m.data?.reachable;
      if (now && !wasReachable) reload();
      wasReachable = now;
    });
    let wasAway = isAway(hostById(host));
    const offLink = effect(() => {
      const away = isAway(hostById(host));
      if (wasAway && !away) reload();
      wasAway = away;
    });
    return () => {
      clearTimeout(timer.current);
      seq.current++;
      offEvents();
      offHost();
      offLink();
    };
  }, [host, path]);

  const h = hostById(host);
  // An away host shows its last known list under the offline banner instead.
  const unreachable = !isAway(h) && (!!error?.unreachable || h?.status.reachable === false);
  return { data, error, reload, unreachable };
}

/**
 * useHostList for several hosts at once (the All hosts views): the same list from
 * each, kept fresh the same way. sub is the path under /api/hosts/{id}/.
 */
export function useEachHost<T>(ids: string[], sub: string, eventTypes: string[], debounceMs = 250): Record<string, HostList<T>> {
  const [state, setState] = useState<Record<string, { data?: T; error?: ApiError }>>({});
  const reloads = useRef<Record<string, () => Promise<void>>>({});
  const key = ids.join('\n');

  useEffect(() => {
    setState({});
    const stops: (() => void)[] = [];
    let alive = true;
    for (const id of ids) {
      let seq = 0;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const reload = async () => {
        const mine = ++seq;
        try {
          const d = await get<T>(hostPath(id, sub));
          if (alive && mine === seq) setState((s) => ({ ...s, [id]: { data: d } }));
        } catch (e) {
          if (alive && mine === seq) setState((s) => ({ ...s, [id]: { data: s[id]?.data, error: e as ApiError } }));
        }
      };
      reloads.current[id] = reload;
      reload();
      stops.push(
        live.subscribe(`events/${id}`, (m) => {
          if (m.type === 'resync') return void reload();
          if (m.type === 'docker' && eventTypes.includes(m.data?.type)) {
            clearTimeout(timer);
            timer = setTimeout(reload, debounceMs);
          }
        }),
      );
      let wasAway = isAway(hostById(id));
      stops.push(
        effect(() => {
          const h = hostById(id);
          const away = isAway(h);
          if (wasAway && !away) reload();
          wasAway = away;
        }),
      );
      stops.push(() => clearTimeout(timer));
    }
    return () => {
      alive = false;
      stops.forEach((f) => f());
    };
  }, [key, sub]);

  const out: Record<string, HostList<T>> = {};
  for (const id of ids) {
    const s = state[id] ?? {};
    const h = hostById(id);
    out[id] = {
      data: s.data,
      error: s.error,
      reload: () => reloads.current[id]?.() ?? Promise.resolve(),
      unreachable: !isAway(h) && (!!s.error?.unreachable || h?.status.reachable === false),
    };
  }
  return out;
}
