// Networks (board 07): Custom/Built-in filters, origin and flags, member chips, inspect
// panel with connect and disconnect, Create network, and the remove confirmation.
import { HostSub } from '../../components/HostSwitcher';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { dockerPath, get, post, request } from '../../lib/api';
import { containerHref, currentHost, hostLabel } from '../../lib/hosts';
import { PagePrune } from '../dashboard/PruneDialog';
import { query, setQuery } from '../../lib/router';
import { useHostList } from '../../lib/useHostList';
import { plural, shortId } from '../../lib/format';
import type { ContainerSummary } from '../../lib/volumes';
import { summaryName } from '../../lib/volumes';
import { byNetworkOrder, CIDR4, DOCKLET_LABEL, gatewayOf, inSubnet, IPV4, isBuiltIn, type Member, type Network, NETWORK_NAME, networkMembers, networkOrigin, subnetOf } from '../../lib/networks';
import { Segmented } from '../../components/Segmented';
import { FilterBox } from '../../components/FilterBox';
import { type Column, Table } from '../../components/Table';
import { Chip } from '../../components/Status';
import { ConfirmDialog, Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { Checkbox, ErrorAlert, Field, Select, TextInput } from '../../components/form';
import { notify } from '../../components/Toasts';
import { DockerUnreachable, LoadError, NoMatch } from '../../components/States';
import { Fact, Facts, SidePanel } from '../../components/SidePanel';
import { narrow } from '../../lib/viewport';
import { MobileNetworks } from '../resources/MobileNetworks';

type Filter = 'all' | 'custom' | 'builtin';
const FILTERS: { value: Filter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'custom', label: 'Custom' },
  { value: 'builtin', label: 'Built-in' },
];

export function Networks() {
  const host = currentHost.value;
  const q = query.value;
  const filter = (q.get('filter') as Filter) || 'all';
  const text = q.get('q') ?? '';
  const inspect = q.get('inspect');
  const nets = useHostList<Network[]>(host, dockerPath(host, 'networks'), ['network']);
  const ctrs = useHostList<ContainerSummary[]>(host, dockerPath(host, 'containers/json?all=1'), ['container', 'network']);

  const list = useMemo(() => (nets.data ? [...nets.data].sort(byNetworkOrder) : undefined), [nets.data]);
  const members = useMemo(() => networkMembers(ctrs.data ?? [], nets.data ?? []), [ctrs.data, nets.data]);
  const mem = (n: Network) => members.get(n.Id) ?? [];
  const counts = { all: list?.length ?? 0, custom: 0, builtin: 0 };
  for (const n of list ?? []) counts[isBuiltIn(n) ? 'builtin' : 'custom']++;
  const unused = (list ?? []).filter((n) => !isBuiltIn(n) && !mem(n).length).length;
  const s = text.trim().toLowerCase();
  const visible = list?.filter(
    (n) =>
      (filter === 'all' || (filter === 'builtin') === isBuiltIn(n)) &&
      (!s || n.Name.toLowerCase().includes(s) || subnetOf(n).includes(s) || gatewayOf(n).includes(s) || mem(n).some((m) => m.name.toLowerCase().includes(s))),
  );

  useEffect(() => {
    if (list && inspect && !list.some((n) => n.Name === inspect)) setQuery({ inspect: null });
  }, [list]);

  const reload = () => {
    nets.reload();
    ctrs.reload();
  };
  const create = () => openDialog((close) => <CreateNetwork host={host} onClose={close} onCreated={(name) => setQuery({ inspect: name })} />);
  const remove = (n: Network) => removeNetwork(host, n);
  if (narrow.value) return <MobileNetworks host={host} list={nets} nets={list} members={members} all={ctrs.data ?? []} version={[nets.data, ctrs.data]} reload={reload} />;

  const columns: Column<Network>[] = [
    {
      key: 'name',
      header: 'Name',
      class: 'nowrap',
      cell: (n) => (
        <button type="button" class="linkcell two" onClick={() => setQuery({ inspect: n.Name })} title="Inspect">
          <span>
            <span class="mono" style="font-weight: 500">
              {n.Name}
            </span>
            {isBuiltIn(n) ? <span class="flag">built-in</span> : null}
            {n.Internal ? <span class="flag amber">internal</span> : null}
          </span>
          <span class="muted" style="font-size: 11px">
            {networkOrigin(n, mem(n))}
          </span>
        </button>
      ),
    },
    { key: 'driver', header: 'Driver', class: 'nowrap text-2', cell: (n) => n.Driver },
    { key: 'subnet', header: 'Subnet', class: 'mono nowrap', cell: (n) => subnetOf(n) || <span class="muted">–</span> },
    { key: 'gateway', header: 'Gateway', class: 'mono nowrap muted', cell: (n) => gatewayOf(n) || '–' },
    {
      key: 'members',
      header: 'Containers',
      class: 'chips',
      style: 'min-width: 260px',
      cell: (n) => (
        <span>
          {mem(n).length ? mem(n).map((m) => <Chip key={m.id} name={m.name} running={m.running} href={containerHref(m.name)} />) : <span class="muted" style="font-size: 11px">no containers</span>}
        </span>
      ),
    },
    {
      key: 'actions',
      header: 'Actions',
      class: 'actions',
      cell: (n) => {
        const why = isBuiltIn(n) ? 'Built into Docker' : mem(n).length ? 'Disconnect its containers first' : undefined;
        return (
          <>
            <button type="button" class="btn row" onClick={() => setQuery({ inspect: n.Name })}>
              Inspect
            </button>
            <button type="button" class="btn row danger-text" aria-disabled={why ? 'true' : undefined} title={why} onClick={() => !why && remove(n)}>
              Remove…
            </button>
          </>
        );
      },
    },
  ];

  const name = hostLabel(host);
  if (nets.unreachable) {
    return (
      <section class="page" aria-label="Networks">
        <DockerUnreachable host={name} error={nets.error?.message} onRetry={reload} />
      </section>
    );
  }
  const detail = inspect ? list?.find((n) => n.Name === inspect) : undefined;

  return (
    <div class="split">
      <section class="page" aria-label="Networks">
        <div class="toolbar">
          <div class="title">
            <h1>Networks</h1>
            <span class="sub">
              <HostSub host={host}>{list ? `${plural(list.length, 'network')} · ${counts.custom} custom · ${unused} unused` : null}</HostSub>
            </span>
          </div>
          <Segmented label="Filter" value={filter} onChange={(v) => setQuery({ filter: v === 'all' ? null : v })} options={FILTERS.map((f) => ({ ...f, count: list ? counts[f.value] : undefined }))} />
          <FilterBox label="Filter networks" placeholder="Filter by name, subnet or container" value={text} onValue={(v) => setQuery({ q: v || null })} style="max-width: 320px" />
          <div class="end">
            <button type="button" class="btn" onClick={create}>
              Create network…
            </button>
            <button type="button" class="btn" onClick={() => openDialog((close) => <PagePrune host={host} hostName={name} page="networks" onClose={close} />)}>
              Prune unused…
            </button>
          </div>
        </div>
        {nets.error && !list ? (
          <LoadError title="Couldn't load networks" message={nets.error.message} onRetry={reload} />
        ) : (
          <Table
            label="Networks"
            columns={columns}
            rows={visible}
            rowKey={(n) => n.Id}
            rowClass={(n) => 'h48' + (n.Name === inspect ? ' active' : '')}
            minWidth={860}
            loadingLabel="Loading networks…"
            empty={
              <NoMatch query={text || undefined} onClear={() => setQuery({ filter: null, q: null })}>
                Filtering {FILTERS.find((f) => f.value === filter)!.label.toLowerCase()} networks by name, subnet and container.
              </NoMatch>
            }
          />
        )}
        <div class="pagefoot">
          <span>{list ? `Showing ${visible?.length ?? 0} of ${plural(list.length, 'network')}` : ' '}</span>
          <span>bridge, host and none are built into Docker and can't be removed.</span>
        </div>
      </section>
      {detail ? <NetworkPanel key={detail.Id} host={host} net={detail} members={mem(detail)} all={ctrs.data ?? []} version={[nets.data, ctrs.data]} onClose={() => setQuery({ inspect: null })} /> : null}
    </div>
  );
}

/** Asks, then removes a network nothing is connected to. */
export function removeNetwork(host: string, n: Network) {
  openDialog((close) => (
    <ConfirmDialog
      title={`Remove network ${n.Name}?`}
      confirmLabel="Remove network"
      danger
      onClose={close}
      onConfirm={async () => {
        await request('DELETE', dockerPath(host, `networks/${encodeURIComponent(n.Id)}`));
        notify.ok(`Removed network ${n.Name}`);
      }}
    >
      <p>
        Removes <span class="mono">{n.Name}</span> from {hostLabel(host)}. No containers are connected to it. Compose projects that list it as an external network won't start until it exists again.
      </p>
    </ConfirmDialog>
  ));
}

function NetworkPanel(props: { host: string; net: Network; members: Member[]; all: ContainerSummary[]; version: unknown[]; onClose: () => void }) {
  return (
    <SidePanel label="Network details" name={props.net.Name} sub={networkOrigin(props.net, props.members)} onClose={props.onClose}>
      <NetworkDetails {...props} />
    </SidePanel>
  );
}

/** The inspect panel's facts and its containers with connect and disconnect: beside the list, or in the phone's sheet. */
export function NetworkDetails(props: { host: string; net: Network; members: Member[]; all: ContainerSummary[]; version: unknown[] }) {
  const n = props.net;
  const [ins, setIns] = useState<Network | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  useEffect(() => {
    get<Network>(dockerPath(props.host, `networks/${encodeURIComponent(n.Id)}`)).then(setIns, () => {});
  }, props.version);
  const ipOf = (m: Member) => {
    const ep = ins?.Containers?.[m.id];
    return (ep?.IPv4Address || m.ip || '').replace(/\/\d+$/, '');
  };
  const fixed = n.Name === 'host' || n.Name === 'none';
  const labels = Object.entries(n.Labels ?? {});
  const disconnect = async (m: Member) => {
    setBusy(m.id);
    try {
      await post(dockerPath(props.host, `networks/${encodeURIComponent(n.Id)}/disconnect`), { Container: m.id });
      notify.ok(`Disconnected ${m.name} from ${n.Name}`);
    } catch (e) {
      notify.err(`Couldn't disconnect ${m.name}`, (e as Error).message);
    } finally {
      setBusy(null);
    }
  };
  const connect = () => openDialog((close) => <ConnectContainer host={props.host} net={n} all={props.all} members={props.members} onClose={close} />);
  const sample = props.members.find((m) => m.running && m.port) ?? props.members.find((m) => m.running);
  let note: string;
  if (n.Name === 'bridge') note = 'Built into Docker. Containers can be connected and disconnected, but the network can’t be removed. Containers on it reach each other by IP address only, not by name.';
  else if (n.Name === 'host') note = 'Built into Docker. Containers here use the machine’s own network directly. Choose it when a container is created; it can’t be removed.';
  else if (n.Name === 'none') note = 'Built into Docker. Containers here have no network. Choose it when a container is created; it can’t be removed.';
  else note = 'Containers on this network can reach each other by name' + (sample ? `, for example ${sample.port ? `http://${sample.name}:${sample.port}` : sample.name}.` : '.');
  if (n.Internal) note += ' It’s internal, so they can’t reach the internet.';
  return (
    <>
      <Facts>
        <Fact k="ID">{shortId(n.Id)}</Fact>
        <Fact k="Driver">{n.Driver}</Fact>
        <Fact k="Scope">{n.Scope}</Fact>
        <Fact k="Subnet">{subnetOf(n) || '–'}</Fact>
        <Fact k="Gateway">{gatewayOf(n) || '–'}</Fact>
        <Fact k="Internal">{n.Internal ? 'yes' : 'no'}</Fact>
        <Fact k="IPv6">{n.EnableIPv6 ? 'on' : 'off'}</Fact>
        {Object.keys(n.Options ?? {}).length ? <Fact k="Options">{Object.entries(n.Options!).map(([k, v]) => <div key={k}>{`${k}=${v}`}</div>)}</Fact> : null}
        <Fact k="Labels" plain={!labels.length}>
          {labels.length ? labels.map(([k, v]) => <div key={k}>{v ? `${k}=${v}` : k}</div>) : <span class="muted">none</span>}
        </Fact>
      </Facts>
      <div class="sect">
        <div class="sect-head">
          <b>{plural(props.members.length, 'connected container')}</b>
          {fixed ? null : (
            <button type="button" class="btn sm" onClick={connect}>
              Connect container…
            </button>
          )}
        </div>
        {props.members.map((m) => (
          <div class="member" key={m.id}>
            <span class="dot" style={`background: ${m.running ? 'var(--green)' : '#4A4F59'}`} />
            <a href={containerHref(m.name)} class={m.running ? '' : 'muted'}>
              {m.name}
            </a>
            <span class="mono">{ipOf(m) || (m.running ? '' : 'stopped')}</span>
            {fixed ? null : (
              <button type="button" class="btn row" aria-label={`Disconnect ${m.name}`} disabled={busy === m.id} onClick={() => disconnect(m)}>
                {busy === m.id ? 'Disconnecting…' : 'Disconnect'}
              </button>
            )}
          </div>
        ))}
        <span class="sect-note" style="margin-top: 6px">
          {note}
        </span>
      </div>
    </>
  );
}

function ConnectContainer(props: { host: string; net: Network; all: ContainerSummary[]; members: Member[]; onClose: () => void }) {
  const on = new Set(props.members.map((m) => m.id));
  const options = props.all
    .filter((c) => !on.has(c.Id) && !('host' in (c.NetworkSettings?.Networks ?? {})) && !('none' in (c.NetworkSettings?.Networks ?? {})))
    .map((c) => ({ value: c.Id, label: summaryName(c) + (c.State === 'running' ? '' : ` (${c.State})`) }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const [id, setId] = useState(options[0]?.value ?? '');
  const [ip, setIp] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const subnet = subnetOf(props.net);
  const ipErr = ip && (!IPV4.test(ip) ? 'Use an IPv4 address like 172.20.0.50.' : subnet && !inSubnet(ip, subnet) ? `Must be inside ${subnet}.` : '');
  const custom = !isBuiltIn(props.net);
  const submit = async () => {
    if (!id || ipErr) return;
    setBusy(true);
    setErr('');
    try {
      await post(dockerPath(props.host, `networks/${encodeURIComponent(props.net.Id)}/connect`), { Container: id, EndpointConfig: ip ? { IPAMConfig: { IPv4Address: ip } } : {} });
      notify.ok(`Connected ${options.find((o) => o.value === id)?.label.replace(/ \(.*\)$/, '')} to ${props.net.Name}`);
      props.onClose();
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={`Connect a container to ${props.net.Name}`}
      size="sm"
      closeButton
      busy={busy}
      onClose={props.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={!id || !!ipErr || busy}>
            {busy ? 'Connecting…' : 'Connect'}
          </Button>
        </>
      }
    >
      {options.length ? (
        <>
          <Field label="Container">{(fid) => <Select id={fid} value={id} onValue={setId} options={options} />}</Field>
          {custom ? (
            <Field label="IP address (optional)" hint={ipErr ? undefined : subnet ? `Inside ${subnet}. Leave empty to pick one automatically.` : 'Leave empty to pick one automatically.'} error={ipErr || null}>
              {(fid, d) => <TextInput id={fid} aria-describedby={d} mono value={ip} onValue={setIp} invalid={!!ipErr} placeholder="auto" spellcheck={false} autocomplete="off" />}
            </Field>
          ) : null}
        </>
      ) : (
        <p>Every container is already connected, or uses the host or none network.</p>
      )}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

const DRIVERS = [
  { value: 'bridge', label: 'bridge', hint: 'Default, isolated' },
  { value: 'macvlan', label: 'macvlan', hint: 'Own IP on your LAN' },
  { value: 'ipvlan', label: 'ipvlan', hint: 'Shares host MAC' },
];

export function CreateNetwork(props: { host: string; onClose: () => void; onCreated: (name: string) => void }) {
  const [name, setName] = useState('');
  const [driver, setDriver] = useState('bridge');
  const [subnet, setSubnet] = useState('');
  const [gateway, setGateway] = useState('');
  const [parent, setParent] = useState('');
  const [internal, setInternal] = useState(false);
  const [compose, setCompose] = useState(true);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const nameErr = name && !NETWORK_NAME.test(name) ? 'Start with a letter or number; then letters, numbers, dots, dashes and underscores.' : '';
  const subnetErr = subnet && !CIDR4.test(subnet) ? 'Use CIDR notation, like 172.23.0.0/16.' : '';
  const gatewayErr = gateway ? (!IPV4.test(gateway) ? 'Use an IPv4 address, like 172.23.0.1.' : !subnet ? 'Set a subnet to choose the gateway.' : !subnetErr && !inSubnet(gateway, subnet) ? `Must be inside ${subnet}.` : '') : '';
  const invalid = !name || !!nameErr || !!subnetErr || !!gatewayErr;
  const lan = driver !== 'bridge';
  const submit = async () => {
    if (invalid) return;
    setBusy(true);
    setErr('');
    try {
      const body = {
        Name: name,
        Driver: driver,
        Internal: internal,
        Attachable: compose,
        Labels: { [DOCKLET_LABEL]: 'true' },
        IPAM: { Driver: 'default', Config: subnet ? [{ Subnet: subnet, ...(gateway ? { Gateway: gateway } : {}) }] : [] },
        Options: lan && parent ? { parent } : {},
      };
      await post(dockerPath(props.host, 'networks/create'), body);
      notify.ok(`Created network ${name}`);
      props.onClose();
      props.onCreated(name);
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Create network"
      label="Create network"
      closeButton
      busy={busy}
      onClose={props.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={invalid || busy}>
            {busy ? 'Creating…' : 'Create'}
          </Button>
        </>
      }
    >
      <Field label="Name" error={nameErr || null}>
        {(id, d) => <TextInput id={id} aria-describedby={d} mono value={name} onValue={setName} invalid={!!nameErr} placeholder="backend" spellcheck={false} autocapitalize="off" autocomplete="off" />}
      </Field>
      <div class="field">
        <span class="label" id="drv-label">
          Driver
        </span>
        <div class="radios" role="radiogroup" aria-labelledby="drv-label">
          {DRIVERS.map((d) => (
            <button
              key={d.value}
              type="button"
              role="radio"
              class="radio"
              aria-checked={driver === d.value}
              tabIndex={driver === d.value ? 0 : -1}
              onClick={() => setDriver(d.value)}
              onKeyDown={(e) => {
                const i = DRIVERS.findIndex((x) => x.value === driver);
                const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
                if (!step) return;
                e.preventDefault();
                const next = DRIVERS[(i + step + DRIVERS.length) % DRIVERS.length];
                setDriver(next.value);
                ((e.currentTarget as HTMLElement).parentElement!.children[DRIVERS.indexOf(next)] as HTMLElement).focus();
              }}
            >
              <span>{d.label}</span>
              <span>{d.hint}</span>
            </button>
          ))}
        </div>
      </div>
      {lan ? (
        <Field label="Parent interface (optional)" hint="The host's LAN interface, like eth0. Without one, Docker uses a dummy interface and the network stays inside this machine.">
          {(id, d) => <TextInput id={id} aria-describedby={d} mono value={parent} onValue={setParent} placeholder="eth0" spellcheck={false} autocomplete="off" />}
        </Field>
      ) : null}
      <div class="row2">
        <Field label="Subnet (optional)" error={subnetErr || null}>
          {(id, d) => <TextInput id={id} aria-describedby={d} mono value={subnet} onValue={setSubnet} invalid={!!subnetErr} placeholder="auto, e.g. 172.23.0.0/16" spellcheck={false} autocomplete="off" />}
        </Field>
        <Field label="Gateway (optional)" error={gatewayErr || null}>
          {(id, d) => <TextInput id={id} aria-describedby={d} mono value={gateway} onValue={setGateway} invalid={!!gatewayErr} placeholder="auto" spellcheck={false} autocomplete="off" />}
        </Field>
      </div>
      <Checkbox class="two" checked={internal} onChange={setInternal}>
        <span>
          <span>Internal</span>
          <span>Containers can talk to each other but not to the internet.</span>
        </span>
      </Checkbox>
      <Checkbox class="two" checked={compose} onChange={setCompose}>
        <span>
          <span>Usable from Compose projects</span>
          <span>Reference it as an external network in compose.yaml.</span>
        </span>
      </Checkbox>
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}
