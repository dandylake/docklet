// Docker's container inspect, the fields the detail page uses.
import type { Container, Kind } from './containers';

export interface HealthLog {
  Start: string;
  End: string;
  ExitCode: number;
  Output: string;
}
export interface Inspect {
  Id: string;
  Name: string;
  Created: string;
  Image: string;
  RestartCount: number;
  Path?: string;
  Args?: string[];
  State: {
    Status: string;
    Running: boolean;
    Paused: boolean;
    Restarting: boolean;
    OOMKilled: boolean;
    Dead: boolean;
    ExitCode: number;
    Error?: string;
    StartedAt: string;
    FinishedAt: string;
    Health?: { Status: string; FailingStreak: number; Log: HealthLog[] | null };
  };
  Config: {
    Image: string;
    User?: string;
    WorkingDir?: string;
    Cmd?: string[] | null;
    Entrypoint?: string[] | null;
    Env?: string[] | null;
    Labels?: Record<string, string> | null;
    ExposedPorts?: Record<string, object> | null;
    Healthcheck?: { Test?: string[]; Interval?: number } | null;
  };
  HostConfig: { RestartPolicy?: { Name: string; MaximumRetryCount?: number }; Memory?: number; NanoCpus?: number };
  NetworkSettings: {
    Ports?: Record<string, { HostIp: string; HostPort: string }[] | null> | null;
    Networks?: Record<string, { IPAddress: string; GlobalIPv6Address?: string }> | null;
  };
  Mounts?: { Type: string; Name?: string; Source: string; Destination: string; RW: boolean }[] | null;
}

/** The same reading of Docker's state as the agent's Classify. */
export function classify(s: Inspect['State']): { kind: Kind; attention: boolean } {
  switch (s.Status) {
    case 'running':
      if (s.Health?.Status === 'unhealthy') return { kind: 'unhealthy', attention: true };
      if (s.Health?.Status === 'starting') return { kind: 'starting', attention: false };
      return { kind: 'running', attention: false };
    case 'restarting':
      return { kind: 'crashloop', attention: true };
    case 'paused':
      return { kind: 'paused', attention: false };
    case 'exited':
      if (s.OOMKilled) return { kind: 'oom', attention: true };
      if (s.ExitCode !== 0) return { kind: 'crashed', attention: true };
      return { kind: 'exited', attention: false };
    case 'dead':
      return { kind: 'dead', attention: true };
    default:
      return { kind: s.Status as Kind, attention: false };
  }
}

export const nameOf = (i: Inspect) => i.Name.replace(/^\//, '');
export const project = (i: Inspect) => i.Config.Labels?.['com.docker.compose.project'];

/** Enough of a list entry for the Remove dialog and row helpers. */
export function asContainer(i: Inspect): Container {
  const { kind, attention } = classify(i.State);
  return {
    id: i.Id,
    name: nameOf(i),
    image: i.Config.Image,
    imageId: i.Image,
    project: project(i),
    service: i.Config.Labels?.['com.docker.compose.service'],
    state: i.State.Status,
    status: '',
    kind,
    attention,
    health: i.State.Health?.Status,
    exitCode: i.State.ExitCode,
    oomKilled: i.State.OOMKilled,
    restartCount: i.RestartCount,
    restartPolicy: i.HostConfig.RestartPolicy?.Name ?? '',
    memLimit: i.HostConfig.Memory ?? 0,
    created: new Date(i.Created).getTime() / 1000,
    startedAt: i.State.StartedAt,
    finishedAt: i.State.FinishedAt,
    ports: null,
    networks: Object.keys(i.NetworkSettings.Networks ?? {}),
  };
}

/** ["CMD-SHELL", "curl -f …"] → "curl -f …" */
export function healthTest(t?: string[]) {
  if (!t || !t.length || t[0] === 'NONE') return '';
  if (t[0] === 'CMD-SHELL') return t.slice(1).join(' ');
  if (t[0] === 'CMD') return t.slice(1).join(' ');
  return t.join(' ');
}

/** Docker durations are nanoseconds; 0 means the default (30 s). */
export function interval(ns?: number) {
  const s = ns ? Math.round(ns / 1e9) : 30;
  return s >= 60 && s % 60 === 0 ? `${s / 60} min` : `${s} s`;
}

export function restartPolicy(i: Inspect) {
  const p = i.HostConfig.RestartPolicy;
  if (!p || !p.Name || p.Name === 'no') return 'no';
  return p.Name === 'on-failure' && p.MaximumRetryCount ? `on-failure:${p.MaximumRetryCount}` : p.Name;
}

export function shellJoin(args?: string[] | null) {
  if (!args || !args.length) return '—';
  return args.map((a) => (/^[\w@%+=:,./-]+$/.test(a) ? a : `'${a.replace(/'/g, `'\\''`)}'`)).join(' ');
}
