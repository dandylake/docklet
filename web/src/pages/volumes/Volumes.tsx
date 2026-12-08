// Volumes (board 06): filters, Compose origin, Used by chips, sizes on demand from
// /system/df, inspect panel with mounts, Create volume, and remove confirmations.
import { HostSub } from '../../components/HostSwitcher';
import { signal, useSignal } from '@preact/signals';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { dockerPath, get, post, request } from '../../lib/api';
import { containerHref, currentHost, hostLabel } from '../../lib/hosts';
import { PagePrune } from '../dashboard/PruneDialog';
import { query, setQuery } from '../../lib/router';
import { useHostList } from '../../lib/useHostList';
import { useTick } from '../../lib/hooks';
import { ago, bytes, date, plural, shortDate } from '../../lib/format';
import { type ContainerSummary, type Volume, type VolumeMount, displayName, isAnonymous, parsePairs, VOLUME_NAME, volumeMounts, volumeOrigin } from '../../lib/volumes';
import { Segmented } from '../../components/Segmented';
import { FilterBox } from '../../components/FilterBox';
import { type Column, SelectionBar, Table } from '../../components/Table';
import { Chip } from '../../components/Status';
import { ConfirmDialog, Dialog, openDialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert, Field, Select, TextInput } from '../../components/form';
import { notify } from '../../components/Toasts';
import { DockerUnreachable, EmptyState, LoadError, NoMatch } from '../../components/States';
import { Fact, Facts, Section, SidePanel } from '../../components/SidePanel';
import { backupUrl, locationHref, startDownload } from '../../lib/files';
import { DiskIcon } from '../../components/icons';
import { narrow } from '../../lib/viewport';
import { MobileVolumes } from '../resources/MobileVolumes';

type Filter = 'all' | 'inuse' | 'unused';
const FILTERS: { value: Filter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'inuse', label: 'In use' },
  { value: 'unused', label: 'Unused' },
];

/** Sizes per host, kept while the tab is open: they come from a slow call, on demand. */
interface Sizes {
  at: number;
  size: Map<string, number>;
}
export const sizes = signal<Record<string, Sizes | 'loading' | { error: string }>>({});

export async function recalculate(host: string) {
  sizes.value = { ...sizes.value, [host]: 'loading' };
  try {
    const df = await get<{ Volumes?: { Name: string; UsageData?: { Size: number } | null }[] | null }>(dockerPath(host, 'system/df?type=volume'));
    const size = new Map<string, number>();
    for (const v of df.Volumes ?? []) if (v.UsageData && v.UsageData.Size >= 0) size.set(v.Name, v.UsageData.Size);
    sizes.value = { ...sizes.value, [host]: { at: Date.now(), size } };
  } catch (e) {
    sizes.value = { ...sizes.value, [host]: { error: (e as Error).message } };
  }
}

export function Volumes() {
  const host = currentHost.value;
  const q = query.value;
  const filter = (q.get('filter') as Filter) || 'all';
  const text = q.get('q') ?? '';
  const inspect = q.get('inspect');
  const vols = useHostList<{ Volumes: Volume[] | null }>(host, dockerPath(host, 'volumes'), ['volume']);
  const ctrs = useHostList<ContainerSummary[]>(host, dockerPath(host, 'containers/json?all=1'), ['container']);
  const selection = useSignal(new Set<string>());
  useTick(30_000);

  const mounts = useMemo(() => volumeMounts(ctrs.data ?? []), [ctrs.data]);
  const list = useMemo(
    () => (vols.data ? [...(vols.data.Volumes ?? [])].sort((a, b) => Number(isAnonymous(a)) - Number(isAnonymous(b)) || a.Name.localeCompare(b.Name)) : undefined),
    [vols.data],
  );
  const used = (v: Volume) => (mounts.get(v.Name)?.length ?? 0) > 0;
  const counts = { all: list?.length ?? 0, inuse: 0, unused: 0 };
  for (const v of list ?? []) counts[used(v) ? 'inuse' : 'unused']++;
  const s = text.trim().toLowerCase();
  const visible = list?.filter(
    (v) =>
      (filter === 'all' || (filter === 'inuse') === used(v)) &&
      (!s || v.Name.toLowerCase().includes(s) || volumeOrigin(v).toLowerCase().includes(s) || (mounts.get(v.Name) ?? []).some((m) => m.container.toLowerCase().includes(s))),
  );

  const sz = sizes.value[host];
  const known = sz && typeof sz === 'object' && 'size' in sz ? sz : undefined;
  const sizeOf = (v: Volume) => known?.size.get(v.Name);
  // Order by size once sizes are known, as the board does; by name before that.
  const ordered = known && visible ? [...visible].sort((a, b) => (sizeOf(b) ?? -1) - (sizeOf(a) ?? -1) || a.Name.localeCompare(b.Name)) : visible;

  useEffect(() => {
    if (!list) return;
    const names = new Set(list.map((v) => v.Name));
    const kept = [...selection.value].filter((k) => names.has(k));
    if (kept.length !== selection.value.size) selection.value = new Set(kept);
    if (inspect && !names.has(inspect)) setQuery({ inspect: null });
  }, [list]);

  const reload = () => {
    vols.reload();
    ctrs.reload();
  };
  // Backups of volumes running containers use: the panel's note about databases comes first.
  const backup = (vs: Volume[]) => {
    const live = vs.filter((v) => mounts.get(v.Name)?.some((m) => m.running));
    const go = () => startDownload(backupUrl(host, vs.map((v) => v.Name)));
    if (!live.length) return go();
    openDialog((close) => (
      <ConfirmDialog title={vs.length === 1 ? `Download a backup of ${displayName(vs[0])}?` : `Download backups of ${plural(vs.length, 'volume')}?`} confirmLabel="Download" onConfirm={go} onClose={close}>
        <p>
          {live.length === 1 ? (
            <>
              <b class="mono">{displayName(live[0])}</b> is in use by a running container.
            </>
          ) : (
            <>{plural(live.length, 'volume')} are in use by running containers.</>
          )}{' '}
          A backup streams each volume as it is at that moment. For databases, stop the container first or use the database’s own dump tool.
        </p>
        {vs.length > 1 ? <p class="muted">You get one .tar.gz with a folder for each volume.</p> : null}
      </ConfirmDialog>
    ));
  };
  if (narrow.value) return <MobileVolumes host={host} list={vols} vols={list} mounts={mounts} reload={reload} />;
  const remove = (vs: Volume[]) => openDialog((close) => <RemoveVolumes host={host} vols={vs} sizeOf={sizeOf} onClose={close} />);
  const create = () => openDialog((close) => <CreateVolume host={host} onClose={close} onCreated={(name) => setQuery({ inspect: name })} />);

  const columns: Column<Volume>[] = [
    {
      key: 'name',
      header: 'Name',
      class: 'nowrap',
      cell: (v) => (
        <button type="button" class="linkcell two" onClick={() => setQuery({ inspect: v.Name })} title={isAnonymous(v) ? v.Name : 'Inspect'}>
          <span class={'mono' + (isAnonymous(v) ? ' muted' : '')} style="font-weight: 500">
            {displayName(v)}
          </span>
          <span class="muted" style="font-size: 11px">
            {volumeOrigin(v)}
          </span>
        </button>
      ),
    },
    { key: 'driver', header: 'Driver', class: 'nowrap text-2', cell: (v) => v.Driver },
    { key: 'size', header: 'Size', class: 'r mono nowrap', cell: (v) => (sizeOf(v) != null ? bytes(sizeOf(v)) : <span class="muted">—</span>) },
    { key: 'created', header: 'Created', class: 'nowrap text-2', cell: (v) => shortDate(v.CreatedAt) },
    {
      key: 'used',
      header: 'Used by',
      class: 'nowrap',
      cell: (v) => {
        const ms = mounts.get(v.Name) ?? [];
        if (!ms.length) return <span class="muted" style="font-size: 11px">unused</span>;
        return [...new Map(ms.map((m) => [m.container, m])).values()].map((m) => <Chip key={m.container} name={m.container} running={m.running} href={containerHref(m.container)} />);
      },
    },
    {
      key: 'actions',
      header: 'Actions',
      class: 'actions',
      cell: (v) => {
        const ms = mounts.get(v.Name) ?? [];
        return (
          <>
            <a class="btn row" href={locationHref('vol:' + v.Name)}>
              Browse
            </a>
            <button type="button" class="btn row" onClick={() => setQuery({ inspect: v.Name })}>
              Inspect
            </button>
            <button type="button" class={'btn row' + (ms.length ? '' : ' danger-text')} disabled={ms.length > 0} title={ms.length ? `Mounted in ${[...new Set(ms.map((m) => m.container))].join(', ')}. Remove the container first.` : undefined} onClick={() => remove([v])}>
              Remove…
            </button>
          </>
        );
      },
    },
  ];

  const name = hostLabel(host);
  if (vols.unreachable) {
    return (
      <section class="page" aria-label="Volumes">
        <DockerUnreachable host={name} error={vols.error?.message} onRetry={reload} />
      </section>
    );
  }
  const total = known && list ? list.reduce((a, v) => a + (sizeOf(v) ?? 0), 0) : undefined;
  const chosen = (list ?? []).filter((v) => selection.value.has(v.Name));
  const inUseChosen = chosen.filter(used).length;
  const detail = inspect ? list?.find((v) => v.Name === inspect) : undefined;

  return (
    <div class="split">
      <section class="page" aria-label="Volumes">
        <div class="toolbar">
          <div class="title">
            <h1>Volumes</h1>
            <span class="sub">
              <HostSub host={host}>{list ? [plural(list.length, 'volume'), total != null ? bytes(total) : null, `${counts.unused} unused`].filter(Boolean).join(' · ') : null}</HostSub>
            </span>
          </div>
          <Segmented label="Filter" value={filter} onChange={(v) => setQuery({ filter: v === 'all' ? null : v })} options={FILTERS.map((f) => ({ ...f, count: list ? counts[f.value] : undefined }))} />
          <FilterBox label="Filter volumes" placeholder="Filter by name or container" value={text} onValue={(v) => setQuery({ q: v || null })} style="max-width: 320px" />
          <div class="end">
            <button type="button" class="btn" onClick={create}>
              Create volume…
            </button>
            <button type="button" class="btn" onClick={() => openDialog((close) => <PagePrune host={host} hostName={name} page="volumes" onClose={close} />)}>
              Prune unused…
            </button>
          </div>
        </div>
        <SelectionBar count={chosen.length} onClear={() => (selection.value = new Set())} note={inUseChosen ? `${inUseChosen} in use and can't be removed` : undefined}>
          <button type="button" class="btn sm" onClick={() => backup(chosen)}>
            Download {chosen.length === 1 ? 'backup' : 'backups'}
          </button>
          <button type="button" class="btn sm danger-text" onClick={() => remove(chosen.filter((v) => !used(v)))} disabled={inUseChosen === chosen.length}>
            Remove…
          </button>
        </SelectionBar>
        {vols.error && !list ? (
          <LoadError title="Couldn't load volumes" message={vols.error.message} onRetry={reload} />
        ) : (
          <Table
            label="Volumes"
            columns={columns}
            rows={ordered}
            rowKey={(v) => v.Name}
            rowClass={(v) => 'h46' + (v.Name === inspect ? ' active' : '')}
            selection={selection}
            selectLabel={(v) => `Select ${v.Name}`}
            minWidth={860}
            loadingLabel="Loading volumes…"
            empty={
              list && list.length === 0 ? (
                <EmptyState icon={<DiskIcon size={28} style="color: var(--blue)" />} title="No volumes yet" action={<button type="button" class="btn" onClick={create}>Create volume…</button>}>
                  Volumes keep container data across restarts and upgrades. Compose creates them for you, or make one here.
                </EmptyState>
              ) : (
                <NoMatch query={text || undefined} onClear={() => setQuery({ filter: null, q: null })}>
                  Filtering {FILTERS.find((f) => f.value === filter)!.label.toLowerCase()} volumes by name, project and container.
                </NoMatch>
              )
            }
          />
        )}
        <div class="pagefoot">
          <span>{list ? `Showing ${ordered?.length ?? 0} of ${plural(list.length, 'volume')}` : ' '}</span>
          <span>
            {sz === 'loading' ? (
              'Calculating sizes…'
            ) : (
              <>
                {known ? `Sizes calculated ${ago(known.at)}` : sz && 'error' in sz ? <span class="red" title={sz.error}>Couldn't calculate sizes</span> : 'Sizes not calculated'} ·{' '}
                <button type="button" class="btn link" onClick={() => recalculate(host)}>
                  {known ? 'Recalculate' : 'Calculate'}
                </button>
              </>
            )}
          </span>
        </div>
      </section>
      {detail ? <VolumePanel key={detail.Name} host={host} vol={detail} mounts={mounts.get(detail.Name) ?? []} size={sizeOf(detail)} onClose={() => setQuery({ inspect: null })} /> : null}
    </div>
  );
}

function VolumePanel(props: { host: string; vol: Volume; mounts: VolumeMount[]; size?: number; onClose: () => void }) {
  const v = props.vol;
  const inUse = props.mounts.length > 0;
  return (
    <SidePanel label="Volume details" name={v.Name} sub={[inUse ? 'In use' : 'Not used by any container', props.size != null ? bytes(props.size) : null].filter(Boolean).join(' · ')} onClose={props.onClose}>
      <div class="side-actions">
        <a class="btn" href={locationHref('vol:' + v.Name)}>
          Browse files
        </a>
        {/* The note under "Mounted in" already says to stop databases first. */}
        <button type="button" class="btn" onClick={() => startDownload(backupUrl(props.host, [v.Name]))}>
          Download backup
        </button>
      </div>
      <VolumeDetails vol={v} mounts={props.mounts} />
    </SidePanel>
  );
}

/** The inspect panel's facts and mounts: beside the list, or in the phone's sheet. */
export function VolumeDetails(props: { vol: Volume; mounts: VolumeMount[] }) {
  const v = props.vol;
  const labels = Object.entries(v.Labels ?? {});
  const opts = Object.entries(v.Options ?? {});
  const inUse = props.mounts.length > 0;
  return (
    <>
      <Facts>
        <Fact k="Driver">{v.Driver}</Fact>
        <Fact k="Mountpoint">{v.Mountpoint}</Fact>
        <Fact k="Created">{date(v.CreatedAt)}</Fact>
        <Fact k="Scope">{v.Scope}</Fact>
        {opts.length ? <Fact k="Options">{opts.map(([k, x]) => <div key={k}>{`${k}=${x}`}</div>)}</Fact> : null}
        <Fact k="Labels" plain={!labels.length}>
          {labels.length ? labels.map(([k, x]) => <div key={k}>{x ? `${k}=${x}` : k}</div>) : <span class="muted">none</span>}
        </Fact>
      </Facts>
      <Section title="Mounted in">
        {props.mounts.map((m) => (
          <div class="mountcard" key={m.container + m.path}>
            <span>
              <a href={containerHref(m.container)}>{m.container}</a>
              <span class={m.rw ? 'text-2' : 'amber'}>{m.rw ? 'read-write' : 'read-only'}</span>
            </span>
            <span class="mono muted">→ {m.path}</span>
          </div>
        ))}
        <span class="sect-note">
          {inUse ? 'Download backup streams the volume as a .tar.gz. For databases, stop the container first or use the database’s own dump tool.' : 'Nothing uses this volume. Removing it deletes its data permanently.'}
        </span>
      </Section>
    </>
  );
}

export function RemoveVolumes(props: { host: string; vols: Volume[]; sizeOf: (v: Volume) => number | undefined; onClose: () => void }) {
  const list = props.vols;
  const one = list.length === 1 ? list[0] : null;
  const hname = hostLabel(props.host);
  const size = (v: Volume) => (props.sizeOf(v) != null ? bytes(props.sizeOf(v)) : null);
  const run = async () => {
    const failed: string[] = [];
    for (const v of list) {
      await request('DELETE', dockerPath(props.host, `volumes/${encodeURIComponent(v.Name)}`)).catch((e: Error) => failed.push(`${displayName(v)}: ${e.message}`));
    }
    if (failed.length) throw new Error(failed.join('\n'));
    notify.ok(one ? `Removed volume ${displayName(one)}` : `Removed ${plural(list.length, 'volume')}`);
  };
  return (
    <ConfirmDialog title={one ? `Remove volume ${displayName(one)}?` : `Remove ${plural(list.length, 'volume')}?`} confirmLabel={one ? 'Remove volume' : `Remove ${list.length} volumes`} danger onConfirm={run} onClose={props.onClose}>
      <p>
        {one ? (
          <>
            Removes <span class="mono">{displayName(one)}</span>
            {size(one) ? ` (${size(one)})` : ''} from {hname}. <span class="red">Deletes its data permanently.</span>
          </>
        ) : (
          <>
            Removes these volumes from {hname}. <span class="red">Deletes their data permanently.</span>
          </>
        )}
      </p>
      {!one ? (
        <div class="inset" style="max-height: 200px; overflow: auto">
          {list.map((v) => (
            <span key={v.Name} style="display: flex; justify-content: space-between; gap: 10px; font-size: 12px">
              <span class="mono">{displayName(v)}</span>
              <span class="muted mono">{size(v) ?? ''}</span>
            </span>
          ))}
        </div>
      ) : null}
    </ConfirmDialog>
  );
}

export function CreateVolume(props: { host: string; onClose: () => void; onCreated: (name: string) => void }) {
  const [name, setName] = useState('');
  const [driver, setDriver] = useState('local');
  const [drivers, setDrivers] = useState<string[]>(['local']);
  const [adv, setAdv] = useState(false);
  const [optsText, setOpts] = useState('');
  const [labelsText, setLabels] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    get<{ Plugins?: { Volume?: string[] | null } }>(dockerPath(props.host, 'info')).then(
      (i) => setDrivers([...new Set(['local', ...(i.Plugins?.Volume ?? [])])]),
      () => {},
    );
  }, []);
  const nameErr = name && !VOLUME_NAME.test(name) ? 'Use at least 2 characters: letters, numbers, dots, dashes and underscores, starting with a letter or number.' : '';
  const submit = async () => {
    if (!name || nameErr) return;
    setErr('');
    let DriverOpts: Record<string, string>, Labels: Record<string, string>;
    try {
      DriverOpts = parsePairs(optsText, 'Driver options');
      Labels = parsePairs(labelsText, 'Labels');
    } catch (e) {
      setAdv(true);
      return setErr((e as Error).message);
    }
    setBusy(true);
    try {
      // Docker's create returns the existing volume for a taken name, so check first.
      const same = await get<{ Volumes: Volume[] | null }>(dockerPath(props.host, `volumes?filters=${encodeURIComponent(JSON.stringify({ name: [name] }))}`));
      if ((same.Volumes ?? []).some((v) => v.Name === name)) throw new Error(`A volume named ${name} already exists.`);
      await post(dockerPath(props.host, 'volumes/create'), { Name: name, Driver: driver, DriverOpts, Labels });
      notify.ok(`Created volume ${name}`);
      props.onClose();
      props.onCreated(name);
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Dialog
      title="Create volume"
      label="Create volume"
      closeButton
      busy={busy}
      onClose={props.onClose}
      onSubmit={submit}
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={!name || !!nameErr || busy}>
            {busy ? 'Creating…' : 'Create'}
          </Button>
        </>
      }
    >
      <Field label="Name" hint={nameErr ? undefined : 'Letters, numbers, dots, dashes and underscores.'} error={nameErr}>
        {(id, d) => <TextInput id={id} aria-describedby={d} mono value={name} onValue={setName} invalid={!!nameErr} placeholder="jellyfin_cache" spellcheck={false} autocapitalize="off" autocomplete="off" />}
      </Field>
      <Field label="Driver">{(id) => <Select id={id} value={driver} onValue={setDriver} options={drivers.map((d) => ({ value: d, label: d }))} />}</Field>
      <button type="button" class="btn link" style="align-self: flex-start" aria-expanded={adv} onClick={() => setAdv(!adv)}>
        {adv ? 'Hide advanced options' : 'Advanced: driver options and labels'}
      </button>
      {adv ? (
        <>
          <Field label="Driver options (one per line)" hint={driver === 'local' ? 'For a bind to a host folder: type=none, o=bind, device=/path/on/host' : undefined}>
            {(id, d) => <textarea id={id} aria-describedby={d} class="textarea mono" rows={3} value={optsText} onInput={(e) => setOpts((e.target as HTMLTextAreaElement).value)} spellcheck={false} placeholder={'type=none\no=bind\ndevice=/mnt/ssd/jellyfin-cache'} />}
          </Field>
          <Field label="Labels (key=value, one per line)">
            {(id) => <textarea id={id} class="textarea mono" rows={2} value={labelsText} onInput={(e) => setLabels((e.target as HTMLTextAreaElement).value)} spellcheck={false} placeholder="backup=nightly" />}
          </Field>
        </>
      ) : null}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}
