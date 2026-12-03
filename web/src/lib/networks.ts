// Networks: Docker's network JSON, membership from the container list, origin text,
// and the Create form's checks.
import { shortDate } from './format';
import { type ContainerSummary, summaryName } from './volumes';

export interface Network {
  Id: string;
  Name: string;
  Created?: string;
  Scope: string;
  Driver: string;
  EnableIPv6?: boolean;
  IPAM?: { Config?: { Subnet?: string; Gateway?: string }[] | null } | null;
  Internal?: boolean;
  Attachable?: boolean;
  Labels?: Record<string, string> | null;
  Options?: Record<string, string> | null;
  /** Filled by inspect only; the list leaves it empty. */
  Containers?: Record<string, { Name: string; IPv4Address?: string; IPv6Address?: string }> | null;
}

export interface Member {
  id: string;
  name: string;
  running: boolean;
  ip: string;
  project?: string;
  /** First container port, for the "reach it by name" example. */
  port?: number;
}

export const BUILT_IN = ['bridge', 'host', 'none'];
export const isBuiltIn = (n: Pick<Network, 'Name'>) => BUILT_IN.includes(n.Name);
export const DOCKLET_LABEL = 'docklet.created';

/** Network ID (and name, for engines that leave NetworkID out) → its containers. */
export function networkMembers(list: ContainerSummary[], nets: Network[]): Map<string, Member[]> {
  const byName = new Map(nets.map((n) => [n.Name, n.Id]));
  const m = new Map<string, Member[]>();
  for (const c of list) {
    const ports = c.Ports ?? [];
    for (const [name, ep] of Object.entries(c.NetworkSettings?.Networks ?? {})) {
      const id = ep.NetworkID || byName.get(name);
      if (!id) continue;
      const arr = m.get(id) ?? [];
      arr.push({
        id: c.Id,
        name: summaryName(c),
        running: c.State === 'running',
        ip: c.State === 'running' ? (ep.IPAddress ?? '') : '',
        project: c.Labels?.['com.docker.compose.project'],
        port: ports.map((p) => p.PrivatePort).sort((a, b) => a - b)[0],
      });
      m.set(id, arr);
    }
  }
  for (const arr of m.values()) arr.sort((a, b) => Number(b.running) - Number(a.running) || a.name.localeCompare(b.name));
  return m;
}

/** Where a network came from, as the board words it. */
export function networkOrigin(n: Network, members: Member[], now = new Date()): string {
  if (n.Name === 'bridge') return 'Docker default';
  if (n.Name === 'host') return "Uses the machine's own network";
  if (n.Name === 'none') return 'No networking';
  const own = n.Labels?.['com.docker.compose.project'];
  if (own) return `Compose project · ${own}`;
  const projects = new Set(members.map((m) => m.project).filter(Boolean));
  const ext = projects.size ? ` · external in ${projects.size === 1 ? '1 project' : `${projects.size} projects`}` : '';
  if (n.Labels?.[DOCKLET_LABEL] === 'true') return 'Created in Docklet' + ext;
  return `Created ${shortDate(n.Created, now)}` + ext;
}

export const subnetOf = (n: Network) => n.IPAM?.Config?.find((c) => c.Subnet)?.Subnet ?? '';
export const gatewayOf = (n: Network) => n.IPAM?.Config?.find((c) => c.Gateway)?.Gateway ?? '';

/** Built-ins last, in Docker's order; the rest by name. */
export function byNetworkOrder(a: Network, b: Network) {
  const ia = BUILT_IN.indexOf(a.Name);
  const ib = BUILT_IN.indexOf(b.Name);
  if (ia !== ib) return ia === -1 ? -1 : ib === -1 ? 1 : ia - ib;
  return a.Name.localeCompare(b.Name);
}

const octet = '(25[0-5]|2[0-4]\\d|1\\d\\d|[1-9]?\\d)';
export const IPV4 = new RegExp(`^${octet}(\\.${octet}){3}$`);
export const CIDR4 = new RegExp(`^${octet}(\\.${octet}){3}/(3[0-2]|[12]?\\d)$`);
/** Docker's rule for network names is loose; this matches what the CLI accepts in practice. */
export const NETWORK_NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/;

/** Is ip inside the IPv4 subnet? */
export function inSubnet(ip: string, cidr: string): boolean {
  if (!IPV4.test(ip) || !CIDR4.test(cidr)) return false;
  const [base, bits] = cidr.split('/');
  const n = (s: string) => s.split('.').reduce((a, x) => (a << 8) + Number(x), 0) >>> 0;
  const mask = Number(bits) === 0 ? 0 : (~0 << (32 - Number(bits))) >>> 0;
  return (n(ip) & mask) === (n(base) & mask);
}
