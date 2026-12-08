// Networks on a phone (board Mobile · Networks): Compose and custom networks with
// containers, then unused ones, then Docker's built-in three, which can't be
// removed. Each row shows the driver, subnet and who's connected, with the count on
// the right. The sheet holds the desktop panel's facts, connect and disconnect.
import { plural } from '../../lib/format';
import { gatewayOf, isBuiltIn, type Member, type Network, networkOrigin, subnetOf } from '../../lib/networks';
import { query, setQuery } from '../../lib/router';
import type { HostList } from '../../lib/useHostList';
import type { ContainerSummary } from '../../lib/volumes';
import { openDialog } from '../../components/Dialog';
import { HostLine } from '../../components/MobilePage';
import { ActionSheet } from '../../components/RowMenu';
import { NetworkIcon, TrashIcon } from '../../components/icons';
import { CreateNetwork, NetworkDetails, removeNetwork } from '../networks/Networks';
import { MobileResourceList, type ResGroup, type ResRow } from './MobileResourceList';

const BUILT_IN_SUB: Record<string, string> = { bridge: 'default', host: 'shares the host’s network', none: 'no networking' };

export function MobileNetworks(p: { host: string; list: HostList<unknown>; nets?: Network[]; members: Map<string, Member[]>; all: ContainerSummary[]; version: unknown[]; reload: () => void }) {
  const { host, nets } = p;
  const mem = (n: Network) => p.members.get(n.Id) ?? [];
  const unused = (n: Network) => !isBuiltIn(n) && !mem(n).length;
  const toRow = (n: Network): ResRow => {
    const names = mem(n).map((m) => m.name);
    const first = isBuiltIn(n) ? BUILT_IN_SUB[n.Name] : [n.Driver, subnetOf(n)].filter(Boolean).join(' · ');
    const who = names.length ? names.join(', ') : n.Name === 'none' ? '' : 'no containers';
    return {
      key: n.Name,
      name: n.Name,
      label: n.Name,
      tag: isBuiltIn(n) ? { text: 'Built in' } : unused(n) ? { text: 'Unused', amber: true } : undefined,
      sub: [first, who].filter(Boolean).join(' · '),
      meta: String(names.length),
      unused: unused(n),
      warn: unused(n),
      find: [n.Name, subnetOf(n), gatewayOf(n), ...names].join(' ').toLowerCase(),
    };
  };
  const groups: ResGroup[] | undefined = nets && [
    { key: 'custom', title: 'Compose and custom', note: 'containers', rows: nets.filter((n) => !isBuiltIn(n) && mem(n).length).map(toRow) },
    { key: 'unused', title: 'Unused', rows: nets.filter(unused).map(toRow) },
    { key: 'builtin', title: 'Built in', note: 'can’t be removed', rows: nets.filter(isBuiltIn).map(toRow) },
  ];
  const nUnused = nets?.filter(unused).length ?? 0;
  const inspect = query.value.get('inspect');
  const detail = inspect ? nets?.find((n) => n.Name === inspect) : undefined;
  const create = () => openDialog((close) => <CreateNetwork host={host} onClose={close} onCreated={(name) => setQuery({ inspect: name })} />);

  return (
    <MobileResourceList
      title="Networks"
      noun="networks"
      host={host}
      sub={<HostLine host={host}>{nets ? `${plural(nets.length, 'network')} · ${nUnused} unused` : null}</HostLine>}
      action={{ label: 'New', onClick: create }}
      search={{ label: 'Filter networks', placeholder: 'Name, subnet or container' }}
      icon={<NetworkIcon size={18} />}
      list={p.list}
      groups={groups}
      reload={p.reload}
      empty={<p class="mempty mpad">No networks. Docker always has bridge, host and none, so this host's Docker may be starting up.</p>}
    >
      {detail ? <NetworkSheet key={detail.Id} host={host} net={detail} members={mem(detail)} all={p.all} version={p.version} /> : null}
    </MobileResourceList>
  );
}

function NetworkSheet(p: { host: string; net: Network; members: Member[]; all: ContainerSummary[]; version: unknown[] }) {
  const n = p.net;
  const why = isBuiltIn(n) ? 'Built into Docker.' : p.members.length ? 'Disconnect its containers first.' : undefined;
  return (
    <ActionSheet
      title={n.Name}
      label="Network details"
      sub={networkOrigin(n, p.members)}
      icon={<NetworkIcon size={20} />}
      body={<NetworkDetails host={p.host} net={n} members={p.members} all={p.all} version={p.version} />}
      actions={[{ label: 'Remove network…', icon: <TrashIcon size={18} />, danger: true, disabled: !!why, note: why, onSelect: () => removeNetwork(p.host, n) }]}
      closeLabel="Close"
      onClose={() => setQuery({ inspect: null })}
    />
  );
}
