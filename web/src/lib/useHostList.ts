// Loads a host list (containers, images, volumes, networks) and keeps it fresh:
// Docker events on events/{host} trigger a debounced refetch, and so does a
// stream resync, Docker coming back after being unreachable, or a remote host's
// agent linking up again (while it's away the panel answers with the last known list).
import { effect } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, get } from './api';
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
