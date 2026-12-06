// The All hosts dashboard (no board; plan section 4): a compact strip per host,
// each opening that host's dashboard, and Needs attention merged across hosts with
// a Host column.
import { useEffect, useState } from 'preact/hooks';
import { get, hostPath } from '../../lib/api';
import { currentHost, hosts, hostById, isAway } from '../../lib/hosts';
import { live } from '../../lib/stream';
import { useEachHost } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { plural } from '../../lib/format';
import type { Action, Container } from '../../lib/containers';
import type { Issue, MetricsNow, Series } from '../../lib/dashboard';
import { HostSwitcher } from '../../components/HostSwitcher';
import { openDialog } from '../../components/Dialog';
import { runAction } from '../containers/Containers';
import { RemoveDialog } from '../containers/RemoveDialog';
import { AttentionPanel, HostStrip } from './Dashboard';

export function AllHostsDashboard() {
  const list = hosts.value ?? [];
  const ids = list.map((h) => h.id);
  const ctrs = useEachHost<Container[]>(ids, 'containers', ['container']);
  const att = useEachHost<Issue[]>(ids, 'attention', ['container'], 1000);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  useTick(30000);

  // Errors and red problems first, then the longest-standing; hosts in their order.
  const loaded = ids.every((id) => att[id].data || att[id].error);
  const items = loaded ? ids.flatMap((host) => (att[host].data ?? []).map((is) => ({ host, is }))).sort((a, b) => rank(a.is) - rank(b.is) || (a.is.since ?? Infinity) - (b.is.since ?? Infinity)) : undefined;

  const act = async (host: string, is: Issue) => {
    if (is.action === 'remove') {
      const c = ctrs[host].data?.find((x) => x.id === is.id);
      if (c) openDialog((close) => <RemoveDialog host={host} containers={[c]} onClose={close} onRemoved={() => att[host].reload()} />);
      return;
    }
    setBusy((b) => ({ ...b, [is.id]: true }));
    await runAction(host, is, is.action as Action);
    setBusy((b) => ({ ...b, [is.id]: false }));
    att[host].reload();
  };

  const away = list.filter(isAway).length;
  const total = ids.reduce((n, id) => n + (ctrs[id].data?.length ?? hostById(id)?.status.containers ?? 0), 0);
  return (
    <div class="dash">
      <div class="allhead">
        <h1>
          <HostSwitcher host={currentHost.value} all />
        </h1>
        <span class="muted">
          {plural(list.length, 'host')}
          {away ? ` · ${away} offline` : ''} · {plural(total, 'container')}
        </span>
      </div>
      <div class="strips">
        {list.map((h) => (
          <Strip key={h.id} host={h.id} list={ctrs[h.id].data} />
        ))}
      </div>
      <AttentionPanel items={items} showHost busy={busy} onAct={act} />
    </div>
  );
}

function rank(is: Issue) {
  return is.tone === 'red' ? 0 : 1;
}

function Strip(props: { host: string; list: Container[] | undefined }) {
  const now = useMetricsNow(props.host);
  return <HostStrip host={props.host} list={props.list} now={now} link />;
}

/** A host's latest machine figures: the last sample, kept current from metrics/{host}. */
function useMetricsNow(host: string) {
  const [now, setNow] = useState<MetricsNow | null>(null);
  const away = isAway(hostById(host));
  useEffect(() => {
    let alive = true;
    setNow(null);
    if (away) return;
    get<Series>(hostPath(host, 'metrics?range=15m'))
      .then((s) => alive && setNow((n) => n ?? s.now))
      .catch(() => {});
    const off = live.subscribe(`metrics/${host}`, (m) => {
      if (m.type === 'sample') setNow(m.data as MetricsNow);
    });
    return () => {
      alive = false;
      off();
    };
  }, [host, away]);
  return now;
}
