// Volumes: Docker's volume JSON, container mounts, and the Create form's parsing.

export interface Volume {
  Name: string;
  Driver: string;
  Mountpoint: string;
  CreatedAt?: string;
  Scope: string;
  Labels: Record<string, string> | null;
  Options: Record<string, string> | null;
}

/** The parts of Docker's container summary the Volumes and Networks pages use. */
export interface ContainerSummary {
  Id: string;
  Names: string[];
  State: string;
  Labels?: Record<string, string> | null;
  Ports?: { PrivatePort: number; PublicPort?: number }[] | null;
  Mounts?: { Type: string; Name?: string; Source?: string; Destination: string; RW: boolean }[] | null;
  NetworkSettings?: { Networks?: Record<string, { IPAddress?: string; NetworkID?: string }> | null } | null;
}

export interface VolumeMount {
  container: string;
  running: boolean;
  path: string;
  rw: boolean;
}

export const summaryName = (c: ContainerSummary) => (c.Names?.[0] ?? c.Id.slice(0, 12)).replace(/^\//, '');

/** Volume name → the containers that mount it. */
export function volumeMounts(list: ContainerSummary[]): Map<string, VolumeMount[]> {
  const m = new Map<string, VolumeMount[]>();
  for (const c of list) {
    for (const x of c.Mounts ?? []) {
      if (x.Type !== 'volume' || !x.Name) continue;
      const arr = m.get(x.Name) ?? [];
      arr.push({ container: summaryName(c), running: c.State === 'running', path: x.Destination, rw: x.RW });
      m.set(x.Name, arr);
    }
  }
  for (const arr of m.values()) arr.sort((a, b) => a.container.localeCompare(b.container));
  return m;
}

/** Anonymous volumes have a 64-hex name (or Docker's anonymous label). */
export const isAnonymous = (v: Pick<Volume, 'Name' | 'Labels'>) => /^[0-9a-f]{64}$/.test(v.Name) || (v.Labels != null && 'com.docker.volume.anonymous' in v.Labels);

export function volumeOrigin(v: Volume): string {
  const p = v.Labels?.['com.docker.compose.project'];
  if (p) return `Compose project · ${p}`;
  return isAnonymous(v) ? 'Anonymous volume' : 'Standalone';
}

export const displayName = (v: Volume) => (isAnonymous(v) && v.Name.length > 16 ? v.Name.slice(0, 12) + '…' : v.Name);

/** Docker's rule for volume names. */
export const VOLUME_NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]+$/;

/**
 * Parses "key=value" lines (driver options, labels). Blank lines are skipped; a line
 * without "=" is an error that names its line number.
 */
export function parsePairs(text: string, what: string): Record<string, string> {
  const out: Record<string, string> = {};
  text.split('\n').forEach((raw, i) => {
    const line = raw.trim();
    if (!line) return;
    const eq = line.indexOf('=');
    if (eq <= 0) throw new Error(`${what}, line ${i + 1}: use key=value.`);
    out[line.slice(0, eq).trim()] = line.slice(eq + 1).trim();
  });
  return out;
}
