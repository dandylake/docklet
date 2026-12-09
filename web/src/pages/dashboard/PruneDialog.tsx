// Review and prune (Prune board). Each category is a row with a checkbox (all, some or
// none), its size and how much of it is ticked; it opens to list its items, each with
// a checkbox, a one-line reason and a size. Ticking a volume turns the category, the
// bar and the button red, and the button waits for the "I understand" check.
//
// Pruning runs as a background job. The dialog follows it with a line per category
// while it runs, and says what was freed and what was skipped when it's done. Closing
// it hands the job to the usual notification; the result goes to Activity either way.
//
// On a phone the same review is a tall sheet with each category as a card, and the
// Prune button pinned at the bottom with the volume check above it.
//
// The Images, Volumes and Networks pages open the same dialog with only their own
// categories (PagePrune), calculating disk usage first when there's none.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ApiError, get, hostPath, post } from '../../lib/api';
import { type Job, holdNotice, jobs, onJobDone, runningJob } from '../../lib/jobs';
import type { DiskUsage, MetricsNow, Series } from '../../lib/dashboard';
import { ago, bytes, duration } from '../../lib/format';
import { backupUrl, locationHref, startDownload } from '../../lib/files';
import { live } from '../../lib/stream';
import { narrow } from '../../lib/viewport';
import {
  type Cat,
  type Category,
  type PruneResult,
  type Ticks,
  SEG_COLOURS,
  catSelected,
  catState,
  categories,
  defaultTicks,
  doneLine,
  pruneLabel,
  request,
  skippedLine,
  stepCat,
  stepNote,
  summary,
  tick,
  tickAll,
} from '../../lib/prune';
import { Dialog } from '../../components/Dialog';
import { ErrorAlert } from '../../components/form';
import { Button } from '../../components/Button';
import { AlertIcon, CheckIcon, ChevronDown, ChevronRight } from '../../components/icons';

/** The host's disk, from the metrics stream, for "→ 164.0 GB after" and "free now". */
function useDisk(host: string) {
  const [disk, setDisk] = useState<MetricsNow['disk']>(null);
  useEffect(() => {
    let alive = true;
    get<Series>(hostPath(host, 'metrics?range=15m')).then(
      (s) => alive && s.now?.disk && setDisk(s.now.disk),
      () => {},
    );
    const off = live.subscribe(`metrics/${host}`, (m) => {
      if (m.type === 'sample' && (m.data as MetricsNow).disk) setDisk((m.data as MetricsNow).disk);
    });
    return () => {
      alive = false;
      off();
    };
  }, [host]);
  return disk;
}

function Box(props: { state: 'on' | 'some' | 'off'; danger?: boolean; label: string; onChange: (on: boolean) => void; disabled?: boolean }) {
  return (
    <input
      type="checkbox"
      class={props.danger ? 'danger' : undefined}
      checked={props.state === 'on'}
      disabled={props.disabled}
      aria-label={props.label}
      ref={(el) => {
        if (el) el.indeterminate = props.state === 'some';
      }}
      onChange={() => props.onChange(props.state !== 'on')}
    />
  );
}

export function PruneDialog(props: {
  host: string;
  hostName: string;
  usage: DiskUsage;
  onClose: () => void;
  /** Only these categories, for a page's Prune unused… */
  only?: Cat[];
  /** Categories ticked in full at the start, over the defaults. */
  all?: Cat[];
}) {
  const host = props.host;
  const [u, setU] = useState(props.usage);
  const cats = useMemo(() => categories(u).filter((c) => !props.only || props.only.includes(c.key)), [u]);
  const [ticks, setTicks] = useState<Ticks>(() => defaultTicks(cats, props.all));
  const [open, setOpen] = useState<Cat | ''>(() => cats.find((c) => c.items.length)?.key ?? '');
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [recalc, setRecalc] = useState(false);
  const [err, setErr] = useState('');
  const [job, setJob] = useState<Job | undefined>(undefined);
  const disk = useDisk(host);

  // Recalculate: a fresh calculation, then the defaults over it.
  useEffect(
    () =>
      onJobDone(host, 'diskusage', (j) => {
        if (!recalc || job) return;
        if (j.state === 'failed') {
          setRecalc(false);
          setErr(j.error ?? 'Calculating disk usage failed.');
          return;
        }
        get<DiskUsage>(hostPath(host, 'diskusage')).then(
          (x) => {
            const next = categories(x).filter((c) => !props.only || props.only.includes(c.key));
            setU(x);
            setTicks(defaultTicks(next, props.all));
            setConfirm(false);
            setRecalc(false);
          },
          (e) => (setRecalc(false), setErr((e as ApiError).message)),
        );
      }),
    [host, recalc, !!job],
  );
  const recalculate = () => {
    setErr('');
    setRecalc(true);
    if (!runningJob(host, 'diskusage')) post(hostPath(host, 'diskusage')).catch((e) => (setRecalc(false), setErr((e as ApiError).message)));
  };

  // While the dialog follows the job, its notification stays away.
  useEffect(() => (job ? holdNotice(job.id) : undefined), [job?.id]);

  const s = summary(cats, ticks);
  const canGo = s.items > 0 && (!s.volumes || confirm) && !recalc;

  const submit = async () => {
    if (!canGo) return;
    setBusy(true);
    setErr('');
    try {
      const started = await post<Job>(hostPath(host, 'prune'), request(cats, ticks));
      setJob(started);
    } catch (e) {
      setErr((e as ApiError).message);
    }
    setBusy(false);
  };

  if (job) {
    const now = jobs.value[job.id] ?? job;
    return now.state === 'running' ? (
      <Running hostName={props.hostName} job={now} cats={cats} ticks={ticks} selected={s.selected} onClose={props.onClose} />
    ) : (
      <Done hostName={props.hostName} job={now} disk={disk} onClose={props.onClose} />
    );
  }

  const phone = narrow.value;
  // Only networks (the Networks page): nothing to size, so the summary counts them.
  const counted = cats.every((c) => c.sizeless);
  const used = disk ? disk.total - disk.free : 0;
  const hasVolumes = cats.some((c) => c.danger);

  return (
    <Dialog
      title="Review and prune"
      class="prune"
      size="xl"
      closeButton
      meta={
        <>
          <span class="dmeta">
            {props.hostName} · sizes from {ago(u.at)}
          </span>
          <Button small class="precalc" busy={recalc} onClick={recalculate}>
            {recalc ? 'Recalculating…' : 'Recalculate'}
          </Button>
        </>
      }
      onClose={props.onClose}
      busy={busy}
      bodyClass="pbody"
      onSubmit={submit}
      initialFocus="footer button[type=submit]"
      footer={
        <>
          {s.volumes ? (
            <label class="pconfirm">
              <input type="checkbox" class="danger" checked={confirm} onChange={(e) => setConfirm((e.target as HTMLInputElement).checked)} />
              <span>I understand the ticked volumes and the data in them are deleted for good.</span>
            </label>
          ) : null}
          <span class={'pnote' + (s.volumes ? ' red' : '')}>{s.volumes ? 'Volume data is deleted for good. This can’t be undone.' : hasVolumes ? 'Unused volumes stay unless you tick them.' : ''}</span>
          <Button variant="cancel" onClick={props.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant={s.volumes ? 'danger' : 'primary'} busy={busy} disabled={!canGo}>
            {pruneLabel(s, counted ? 'network' : undefined)}
          </Button>
        </>
      }
    >
      {counted ? (
        <div class="psum">
          <span class="psumline">
            <span class="pbig">{s.items}</span>
            <span class="pof">
              {phone ? 'of' : 'selected of'} {s.all} unused {s.all === 1 ? 'network' : 'networks'}
              {phone ? '' : ' · they take no disk space'}
            </span>
          </span>
          <span class="pbar" aria-hidden="true">
            {s.items && s.all ? <span style={{ width: `${((s.items / s.all) * 100).toFixed(2)}%`, background: 'var(--blue)' }} /> : null}
          </span>
        </div>
      ) : (
        <div class="psum">
          <span class="psumline">
            <span class="pbig">{bytes(s.selected)}</span>
            <span class="pof">
              {phone ? 'of' : 'selected of'} {bytes(s.total)}
              {phone ? '' : ' reclaimable'} · {s.items} {s.items === 1 ? 'item' : 'items'}
            </span>
            {disk && !phone ? (
              <span class="pdisk">
                Disk {bytes(used, 0)} of {bytes(disk.total, 0)} used → {bytes(Math.max(0, used - s.selected))} after
              </span>
            ) : null}
          </span>
          <span class="pbar" aria-hidden="true">
            {cats.map((c) => {
              const v = catSelected(c, ticks);
              return v && s.total ? <span key={c.key} style={{ width: `${((v / s.total) * 100).toFixed(2)}%`, background: SEG_COLOURS[c.key] }} /> : null;
            })}
          </span>
          {disk && phone ? (
            <span class="pdisk">
              {bytes(disk.free + s.selected)} free after · {bytes(disk.total, 0)} disk
            </span>
          ) : null}
        </div>
      )}

      <div class="pcats">
        {cats.map((c) => (
          <CategoryRow
            key={c.key}
            host={host}
            c={c}
            ticks={ticks}
            open={open === c.key}
            onOpen={() => setOpen(open === c.key ? '' : c.key)}
            onTicks={setTicks}
            onLeave={props.onClose}
          />
        ))}
      </div>
      {phone && !counted ? <p class="pdefaults">Ticked by default: untagged images and build cache older than 7 days. Volumes stay unless you tick them.</p> : null}
      <ErrorAlert>{err}</ErrorAlert>
    </Dialog>
  );
}

function CategoryRow(props: { host: string; c: Category; ticks: Ticks; open: boolean; onOpen: () => void; onTicks: (t: Ticks) => void; onLeave: () => void }) {
  const { c, ticks } = props;
  const state = catState(c, ticks);
  const empty = !c.items.length;
  const sel = catSelected(c, ticks);
  const n = c.items.filter((i) => ticks[i.key]).length;
  const red = c.danger && state !== 'off';
  const selText = empty ? 'nothing to remove' : sel ? `${bytes(sel)} selected` : n ? `${n} selected` : 'none selected';
  return (
    <div class={'pcat' + (red ? ' hot' : '') + (empty ? ' pcempty' : '')}>
      <div class="pchead">
        <Box state={state} danger={c.danger} disabled={empty} label={`Select all ${c.title.toLowerCase()}`} onChange={(on) => props.onTicks(tickAll(ticks, c, on))} />
        <button type="button" class="pcopen" aria-expanded={props.open} disabled={empty} onClick={props.onOpen}>
          <span class="pctitle">
            <b>{c.title}</b> <span class="pccount">{c.count}</span>
          </span>
          <span class={'pcsel' + (n ? (c.danger ? ' red' : ' on') : '')}>{selText}</span>
          <span class="pcsize">{c.sizeless || empty ? '—' : bytes(c.size)}</span>
          {empty ? <span class="pchev" /> : props.open ? <ChevronDown /> : <ChevronRight />}
        </button>
      </div>
      {props.open && !empty ? (
        <div class="pitems">
          <span class="pwhy">{c.why}</span>
          {c.items.map((i) => (
            <div class="pitem" key={i.key}>
              <div class="pirow">
                <Box state={ticks[i.key] ? 'on' : 'off'} danger={c.danger} label={`Select ${i.name}`} onChange={(on) => props.onTicks(tick(ticks, i.key, on))} />
                <span class="pitext">
                  <span class={'piname' + (i.mono ? ' mono' : '') + (c.danger && ticks[i.key] ? ' red' : '')} title={i.name}>
                    {i.name}
                  </span>
                  <span class="pidetail">{i.detail}</span>
                </span>
                {i.volume ? (
                  <span class="pilinks">
                    <a href={locationHref('vol:' + i.volume, '/', props.host)} onClick={props.onLeave}>
                      Browse
                    </a>
                    <button type="button" class="linkbtn" onClick={() => startDownload(backupUrl(props.host, [i.volume!]))}>
                      Download backup
                    </button>
                  </span>
                ) : null}
                <span class="pisize">{c.sizeless ? '—' : bytes(i.size)}</span>
              </div>
              {i.warn ? <span class="piwarn">{i.warn}</span> : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

// ---- while it runs ----

function Running(props: { hostName: string; job: Job; cats: Category[]; ticks: Ticks; selected: number; onClose: () => void }) {
  const r = (props.job.result ?? {}) as PruneResult;
  const steps = r.steps ?? [];
  const freed = steps.reduce((a, s) => a + s.freed, 0);
  const picked = props.cats.filter((c) => c.items.some((i) => props.ticks[i.key]));
  const idle = props.cats.filter((c) => !picked.includes(c));
  const progress = props.selected ? Math.min(1, freed / props.selected) : Math.max(0, props.job.progress);
  return (
    <Dialog
      title={`Pruning on ${props.hostName}`}
      class="prune"
      size="md"
      label="Pruning"
      meta={
        props.selected ? (
          <span class="prunning">
            {bytes(freed)} of {bytes(props.selected)}
          </span>
        ) : null
      }
      onClose={props.onClose}
      footer={
        <>
          <span class="pnote">Keeps going if you close this. The result shows in Activity.</span>
          <Button onClick={props.onClose}>Close</Button>
        </>
      }
    >
      <span class="pprog" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(progress * 100)}>
        <span style={{ width: `${(progress * 100).toFixed(1)}%` }} />
      </span>
      <div class="plines">
        {picked.map((c) => {
          const done = steps.filter((s) => stepCat(s.key) === c.key);
          const running = r.running && stepCat(r.running) === c.key;
          if (done.length && !running) {
            const sum = { key: done[0].key, freed: done.reduce((a, s) => a + s.freed, 0), removed: done.reduce((a, s) => a + s.removed, 0), failed: done.flatMap((s) => s.failed ?? []) };
            return (
              <div class="pline" key={c.key}>
                <CheckIcon />
                <span class="pltitle">{c.title}</span>
                <span class="plnote">{stepNote(sum)}</span>
                <span class="plsize">{c.sizeless ? '—' : bytes(sum.freed)}</span>
              </div>
            );
          }
          return (
            <div class={'pline' + (running ? ' now' : ' wait')} key={c.key}>
              {running ? <span class="spinner" aria-hidden="true" /> : <span class="pdot" aria-hidden="true" />}
              <span class="pltitle">{c.title}</span>
              <span class="plnote">{running ? 'removing…' : 'waiting'}</span>
              <span class="plsize">{c.sizeless ? '—' : bytes(catSelected(c, props.ticks))}</span>
            </div>
          );
        })}
        {idle.length ? (
          <div class="pline wait">
            <span class="pdot" aria-hidden="true" />
            <span class="pltitle">{idle.map((c, i) => (i ? c.title.toLowerCase() : c.title)).join(', ')}</span>
            <span class="plnote">nothing selected</span>
          </div>
        ) : null}
      </div>
    </Dialog>
  );
}

// ---- when it's done ----

function Done(props: { hostName: string; job: Job; disk: MetricsNow['disk']; onClose: () => void }) {
  const j = props.job;
  const r = (j.result ?? {}) as PruneResult;
  const steps = r.steps ?? [];
  const ok = j.state === 'done';
  const freed = r.freed ?? steps.reduce((a, s) => a + s.freed, 0);
  const took = j.finished ? duration(j.finished - j.started) : '';
  const removed = steps.filter((s) => s.removed || s.freed);
  const skipped = steps.filter((s) => s.failed?.length);
  const title = !ok ? (j.state === 'cancelled' ? 'Prune stopped' : 'Prune failed') : freed ? `Freed ${bytes(freed)}` : 'Pruned';
  return (
    <Dialog
      title={
        <span class="pdonehead">
          <span class={'pdoneicon' + (ok ? '' : ' red')} aria-hidden="true">
            {ok ? <CheckIcon size={16} /> : <AlertIcon size={16} />}
          </span>
          <span class="pdonetitle">
            <span>{title}</span>
            <span class="pdonesub">{[props.hostName, took && `took ${took}`, props.disk && `${bytes(props.disk.free)} free now`].filter(Boolean).join(' · ')}</span>
          </span>
        </span>
      }
      class="prune pdone"
      size="md"
      label={ok ? 'Prune finished' : 'Prune failed'}
      onClose={props.onClose}
      footer={
        <>
          <a class="btn cancel" href="/settings/activity" onClick={props.onClose}>
            View in Activity
          </a>
          <Button onClick={props.onClose}>Done</Button>
        </>
      }
    >
      {!ok && j.error ? <ErrorAlert>{j.error}</ErrorAlert> : null}
      <div class="plines">
        {removed.map((s) => (
          <div class="pline" key={'d' + s.key}>
            <CheckIcon />
            <span class="pltitle">{doneLine(s)}</span>
            <span class="plsize">{s.key === 'networks' ? '—' : bytes(s.freed)}</span>
          </div>
        ))}
        {skipped.map((s) => (
          <div class="pline skip" key={'s' + s.key}>
            <AlertIcon />
            <span class="plskip">
              <span>{skippedLine(s)}</span>
              {s.failed!.map((f) => (
                <span class="plwhy" key={f.name}>
                  <span class="mono">{f.name}</span>: {f.message}
                </span>
              ))}
            </span>
            <span class="plsize muted">{bytes(s.failed!.reduce((a, f) => a + (f.size ?? 0), 0))}</span>
          </div>
        ))}
        {ok && !removed.length && !skipped.length ? <p class="pnone">Nothing needed removing.</p> : null}
      </div>
    </Dialog>
  );
}

// ---- Prune unused… on the Images, Volumes and Networks pages ----

export type PrunePage = 'images' | 'volumes' | 'networks';

export const PAGE_PRUNE: Record<PrunePage, { only: Cat[]; all: Cat[] }> = {
  images: { only: ['images'], all: [] },
  volumes: { only: ['volumes'], all: ['volumes'] },
  networks: { only: ['networks'], all: ['networks'] },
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
      else load().then((x) => alive && setU((had) => had ?? x), fail);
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
      class="prune"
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
