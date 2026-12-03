// The hosts this panel manages. M1 has the built-in local agent only.
import { signal } from '@preact/signals';
import { get } from './api';
import { live } from './stream';

export interface HostStatus {
  reachable: boolean;
  error?: string;
  dockerHost: string;
  name?: string;
  dockerVersion?: string;
  agentVersion: string;
  ncpu?: number;
  memTotal?: number;
}
export interface Host {
  id: string;
  name: string;
  local: boolean;
  status: HostStatus;
}

export const currentHost = signal('local');
export const hosts = signal<Host[] | undefined>(undefined);

export async function loadHosts() {
  hosts.value = await get<Host[]>('/api/hosts');
}

/** Keeps each host's status current from the host/{id} topic. Returns a stop function. */
export function watchHosts() {
  const ids = (hosts.value ?? []).map((h) => h.id);
  const stops = ids.map((id) =>
    live.subscribe(`host/${id}`, (m) => {
      if (m.type === 'resync') {
        loadHosts().catch(() => {});
        return;
      }
      if (m.type !== 'status') return;
      hosts.value = (hosts.value ?? []).map((h) => (h.id === id ? { ...h, status: m.data as HostStatus } : h));
    }),
  );
  return () => stops.forEach((s) => s());
}

export function hostById(id: string) {
  return hosts.value?.find((h) => h.id === id);
}

/** The label pages show for a host: Docker's host name, else the registry name. */
export function hostLabel(id: string) {
  const h = hostById(id);
  return h?.status.name || h?.name || id;
}
