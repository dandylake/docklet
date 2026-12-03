// Loads a host list (containers, images, volumes, networks) and keeps it fresh:
// Docker events on events/{host} trigger a debounced refetch, and so does a
// stream resync or Docker coming back after being unreachable.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, get } from './api';
import { live } from './stream';
import { hostById } from './hosts';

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
    return () => {
      clearTimeout(timer.current);
      seq.current++;
      offEvents();
      offHost();
    };
  }, [host, path]);

  const status = hostById(host)?.status;
  const unreachable = !!error?.unreachable || status?.reachable === false;
  return { data, error, reload, unreachable };
}
