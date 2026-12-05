// Review and prune (Dialogs board), with the image row split in two: dangling images
// (ticked) and unused tagged images (unticked, since images built here may not be
// pullable again). Volumes are never ticked by default; ticking them turns the title
// and the button red. The prune runs as a background job.
//
// The Images, Volumes and Networks pages open the same dialog with only their own
// categories (PagePrune), calculating disk usage first when there's none.
import { useEffect, useState } from 'preact/hooks';
import { ApiError, get, hostPath, post } from '../../lib/api';
import { onJobDone, runningJob } from '../../lib/jobs';
import { type DiskUsage, someNames, volumeSummary } from '../../lib/dashboard';
import { ago, bytes, clock, plural } from '../../lib/format';
import { Dialog } from '../../components/Dialog';
import { Checkbox, ErrorAlert } from '../../components/form';
import { Button } from '../../components/Button';

export type Key = 'dangling' | 'tagged' | 'buildCache' | 'stopped' | 'networks' | 'volumes';

const TICKED: Record<Key, boolean> = { dangling: true, tagged: false, buildCache: true, stopped: true, networks: false, volumes: false };

interface Row {
  key: Key;
  title: string;
  detail: string;
  size: number | null;
  empty: boolean;
  danger?: boolean;
}

function rows(u: DiskUsage): Row[] {
  const stopped = u.stopped.items.map((c) => (c.at ? `${c.name} (exited 0 at ${clock(c.at).slice(0, 5)})` : `${c.name} (never started)`));
  return [
    { key: 'dangling', title: 'Dangling images', detail: u.dangling.count ? `${plural(u.dangling.count, 'untagged image')} left over from rebuilds` : 'None', size: u.dangling.size, empty: !u.dangling.count },
    {
      key: 'tagged',
      title: 'Unused tagged images',
      detail: u.tagged.count ? `${someNames(u.tagged.items.map((i) => i.name))}. Images built on this machine can't be pulled again.` : 'None',
      size: u.tagged.size,
      empty: !u.tagged.count,
    },
    { key: 'buildCache', title: 'Build cache', detail: u.buildCache.size ? 'Layers kept to speed up rebuilds' : 'None', size: u.buildCache.size, empty: !u.buildCache.size },
    {
      key: 'stopped',
      title: 'Stopped containers',
      detail: u.stopped.count ? `${someNames(stopped)}. Untick ${u.stopped.count === 1 ? 'it' : 'them'} if something starts ${u.stopped.count === 1 ? 'it' : 'them'} on a schedule.` : 'None',
      size: u.stopped.size,
      empty: !u.stopped.count,
    },
    { key: 'networks', title: 'Unused networks', detail: u.networks.count ? someNames(u.networks.items.map((n) => n.name)) : 'None', size: null, empty: !u.networks.count },
    {
      key: 'volumes',
      title: 'Unused volumes',
      detail: u.volumes.count ? `${volumeSummary(u.volumes.items)}. Deletes their data permanently.` : 'None',
      size: u.volumes.size,
      empty: !u.volumes.count,
      danger: true,
    },
  ];
}

export function PruneDialog(props: {
  host: string;
  hostName: string;
  usage: DiskUsage;
  onClose: () => void;
  /** Only these categories, for a page's Prune unused… */
  only?: Key[];
  /** Ticked at the start, over the dashboard's defaults. */
  ticked?: Partial<Record<Key, boolean>>;
}) {
  const u = props.usage;
  const list = rows(u).filter((r) => !props.only || props.only.includes(r.key));
  const [on, setOn] = useState<Record<Key, boolean>>({ ...TICKED, ...props.ticked });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const picked = (k: Key) => {
    const r = list.find((r) => r.key === k);
    return !!r && on[k] && !r.empty;
  };
  const hasVolumes = list.some((r) => r.key === 'volumes');
  const total = list.reduce((s, r) => s + (picked(r.key) ? (r.size ?? 0) : 0), 0);
  const any = list.some((r) => picked(r.key));
  const vols = picked('volumes');

  const submit = async () => {
    if (!any) return;
    setBusy(true);
    setErr('');
    try {
      await post(hostPath(props.host, 'prune'), {
        dangling: picked('dangling'),
        tagged: picked('tagged') ? u.tagged.items.map((i) => i.id) : [],
        buildCache: picked('buildCache'),
        containers: picked('stopped') ? u.stopped.items.map((i) => i.id) : [],
        networks: picked('networks') ? u.networks.items.map((i) => i.id) : [],
        volumes: picked('volumes') ? u.volumes.items.map((i) => i.name) : [],
      });
      props.onClose(); // progress shows as a notification
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="Review and prune"
      meta={
        <span class="dmeta">
          {props.hostName} · sizes from {ago(u.at)}
        </span>
      }
      onClose={props.onClose}
      busy={busy}
      size="md"
      onSubmit={submit}
      initialFocus="footer button[type=submit]"
      footer={
        <>
          <span class="pnote">{vols ? 'Includes volume data. This can’t be undone.' : hasVolumes ? 'Volumes are never pruned unless you tick them.' : ''}</span>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant={vols ? 'danger' : 'primary'} busy={busy} disabled={!any}>
            {!any ? 'Nothing selected' : total ? `Prune ${bytes(total)}` : 'Prune'}
          </Button>
        </>
      }
    >
      <div class="prows">
        {list.map((r) => (
          <label key={r.key} class={'prow' + (r.empty ? ' empty' : '')}>
            <Checkbox checked={picked(r.key)} disabled={r.empty} onChange={(v) => setOn({ ...on, [r.key]: v })} aria-label={r.title} />
            <span class="ptext">
              <span class={'ptitle' + (r.danger && picked(r.key) ? ' red' : '')}>{r.title}</span>
              <span class="pdetail">{r.detail}</span>
            </span>
            <span class="psize">{r.size ? bytes(r.size) : '—'}</span>
          </label>
        ))}
      </div>
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

// ---- Prune unused… on the Images, Volumes and Networks pages ----

export type PrunePage = 'images' | 'volumes' | 'networks';

export const PAGE_PRUNE: Record<PrunePage, { only: Key[]; ticked: Partial<Record<Key, boolean>> }> = {
  images: { only: ['dangling', 'tagged'], ticked: { dangling: true, tagged: false } },
  volumes: { only: ['volumes'], ticked: { volumes: true } },
  networks: { only: ['networks'], ticked: { networks: true } },
};

/**
 * A page's Prune unused…: the dialog with that page's categories. With no disk usage
 * yet, or none since the last prune, it calculates it first.
 */
export function PagePrune(props: { host: string; hostName: string; page: PrunePage; onClose: () => void }) {
  const host = props.host;
  const [u, setU] = useState<DiskUsage | undefined>(undefined);
  const [err, setErr] = useState('');
  useEffect(() => {
    let alive = true;
    const fail = (e: unknown) => alive && setErr((e as ApiError).message ?? String(e));
    const load = () => get<DiskUsage>(hostPath(host, 'diskusage'));
    const off = onJobDone(host, 'diskusage', (j) => {
      if (j.state === 'failed') fail(new Error(j.error ?? 'Calculating disk usage failed.'));
      else load().then((x) => alive && setU(x), fail);
    });
    load().then((x) => {
      if (!alive) return;
      if (x.at > 0 && !x.stale) setU(x);
      else if (!runningJob(host, 'diskusage')) post(hostPath(host, 'diskusage')).catch(fail);
    }, fail);
    return () => {
      alive = false;
      off();
    };
  }, [host]);

  if (u) return <PruneDialog host={host} hostName={props.hostName} usage={u} onClose={props.onClose} {...PAGE_PRUNE[props.page]} />;
  return (
    <Dialog
      title="Review and prune"
      meta={<span class="dmeta">{props.hostName}</span>}
      onClose={props.onClose}
      size="md"
      footer={
        <>
          <span class="pnote" />
          <Button variant="cancel" onClick={props.onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled>
            Prune
          </Button>
        </>
      }
    >
      {err ? (
        <ErrorAlert>{err}</ErrorAlert>
      ) : (
        <p class="pcalc">
          <span class="spinner" aria-hidden="true" /> Calculating disk usage… It can take a while on a busy machine.
        </p>
      )}
    </Dialog>
  );
}
