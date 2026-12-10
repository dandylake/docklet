// Image updates (board 24): what the daily check found, grouped by Compose project,
// with what each update does in the side panel, and Roll back for the latest one.
import { useSignal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { currentHost, hostLabel, withHost } from '../../lib/hosts';
import { query, setQuery } from '../../lib/router';
import { ago, plural } from '../../lib/format';
import { jobs } from '../../lib/jobs';
import {
  type ImageUpdate,
  type NotChecked,
  type UpdateJobResult,
  type UpdatesView,
  applyUpdates,
  checkNow,
  defaultTicked,
  fromLabel,
  groupByProject,
  KINDS,
  kindSub,
  releaseNotes,
  type ReleaseNotes,
  rollBack,
  skipUpdate,
  toLabel,
  unpin,
  unskip,
  updateSteps,
  updateWarning,
  versionPair,
  useUpdates,
  when,
  whyNotChecked,
} from '../../lib/updates';
import { Button } from '../../components/Button';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { notify } from '../../components/Toasts';
import { LoadError } from '../../components/States';
import { ArrowRightIcon, CloseIcon, ExternalIcon, RefreshIcon } from '../../components/icons';
import { narrow } from '../../lib/viewport';
import { MobileUpdates } from './MobileUpdates';

type Filter = 'all' | 'build' | 'new';

export function Updates() {
  const host = currentHost.value;
  const { data, error, reload } = useUpdates(host);
  const q = query.value;
  const filter = (q.get('filter') as Filter) || 'all';
  const picked = q.get('c');
  const ticked = useSignal<Set<string> | null>(null);
  const roll = useSignal(true);

  // New builds start ticked; ticks follow the containers that still have updates.
  useEffect(() => {
    if (!data) return;
    const names = new Set(data.updates.map((u) => u.container));
    ticked.value = ticked.value ? new Set([...ticked.value].filter((n) => names.has(n))) : defaultTicked(data.updates);
    if (picked && !names.has(picked)) setQuery({ c: null });
  }, [data]);

  const running = runningUpdates(host);
  const actions = useActions(host, reload);
  if (narrow.value) return <MobileUpdates host={host} data={data} error={error} reload={reload} filter={filter} actions={actions} running={running} />;

  const name = hostLabel(host);
  if (error && !data) {
    return (
      <section class="page" aria-label="Image updates">
        <LoadError title="Couldn't load image updates" message={(error as ApiError).message} onRetry={reload} />
      </section>
    );
  }
  const all = data?.updates ?? [];
  const counts = { all: all.length, build: all.filter((u) => u.kind === 'build').length, new: all.filter((u) => u.kind !== 'build').length };
  const visible = all.filter((u) => filter === 'all' || (filter === 'build' ? u.kind === 'build' : u.kind !== 'build'));
  const groups = groupByProject(visible);
  const tick = ticked.value ?? new Set<string>();
  const chosen = all.filter((u) => tick.has(u.container) && !u.blocked);
  const detail = picked ? all.find((u) => u.container === picked) : undefined;
  const flip = (n: string) => {
    const s = new Set(tick);
    s.has(n) ? s.delete(n) : s.add(n);
    ticked.value = s;
  };
  const allOn = visible.length > 0 && visible.every((u) => tick.has(u.container));
  const bulk = () => actions.confirm(chosen.length ? chosen : all.filter((u) => !u.blocked), roll.value);

  return (
    <div class="upd">
      <main class="updmain">
        <div class="panel updhead">
          <span class="updtitle">
            <span class="updcrumbs">
              <a href={withHost('/images', host)}>Images</a>
              <span>›</span>
            </span>
            <h1>Image updates</h1>
            <span class="sub">{data ? headLine(data, name) : ' '}</span>
          </span>
          <div role="group" aria-label="Filter" class="seg">
            {(
              [
                ['all', 'All'],
                ['build', 'Same tag'],
                ['new', 'New version'],
              ] as [Filter, string][]
            ).map(([v, label]) => (
              <button type="button" key={v} aria-pressed={filter === v} onClick={() => setQuery({ filter: v === 'all' ? null : v })}>
                {label} <span class="count">{counts[v]}</span>
              </button>
            ))}
          </div>
          <Button busy={data?.checking} onClick={() => actions.check()}>
            Check now
          </Button>
          <Button disabled={!all.some((u) => !u.blocked)} onClick={bulk}>
            {chosen.length ? `Update ${chosen.length} selected…` : 'Update all…'}
          </Button>
        </div>

        {data?.recent ? (
          <div class="panel updrecent">
            <RefreshIcon size={16} />
            <span>
              {data.recent.container} was updated {ago(data.recent.at)} ({data.recent.fromLabel} → {data.recent.toLabel}) and has been healthy since.
            </span>
            <Button small variant="row" onClick={() => actions.rollBack(data.recent!.container, data.recent!.fromLabel)}>
              Roll back
            </Button>
          </div>
        ) : null}

        {data?.error ? (
          <div class="panel updnote err">
            The last check failed: {data.error}
          </div>
        ) : null}

        <section aria-label="Updates" class="panel updlist">
          <div class="updrow updth">
            <input type="checkbox" aria-label="Select all" checked={allOn} disabled={!visible.length} onChange={() => (ticked.value = allOn ? new Set([...tick].filter((n) => !visible.some((u) => u.container === n))) : new Set([...tick, ...visible.filter((u) => !u.blocked).map((u) => u.container)]))} />
            <span>Container</span>
            <span>Current</span>
            <span />
            <span>Available</span>
            <span>Change</span>
            <span>Released</span>
            <span />
          </div>
          {!data ? <div class="updempty muted">Loading…</div> : null}
          {data && !all.length ? (
            <div class="updempty">
              {data.at ? (
                <>
                  <b>Everything is up to date.</b>
                  <span class="muted">{plural(data.upToDate, 'container')} checked {when(data.at)}.</span>
                </>
              ) : (
                <>
                  <b>Not checked yet.</b>
                  <span class="muted">Docklet checks every day at 04:00, or now with Check now.</span>
                </>
              )}
            </div>
          ) : null}
          {groups.map((g) => (
            <div key={g.project || '-'} role="rowgroup">
              <div class="updgroup">
                <b>{g.project || 'Standalone'}</b>
                <span>{plural(g.rows.length, 'update')}</span>
                <span class="grow" />
                {g.project && g.rows.length > 1 ? (
                  <button type="button" class="linkbtn" onClick={() => actions.confirm(g.rows.filter((u) => !u.blocked), roll.value, g.project)}>
                    Update project
                  </button>
                ) : null}
              </div>
              {g.rows.map((u) => {
                const r = running.get(u.container);
                return (
                  <div key={u.container} class={'updrow' + (u.container === picked ? ' on' : '')}>
                    <input type="checkbox" aria-label={`Select ${u.container}`} checked={tick.has(u.container)} disabled={!!u.blocked} onChange={() => flip(u.container)} />
                    <span class="updname">
                      <button type="button" onClick={() => setQuery({ c: u.container })}>
                        {u.container}
                      </button>
                      <span class="mono" title={u.image}>
                        {u.image}
                      </span>
                    </span>
                    <span class="mono muted nowrap">{fromLabel(u)}</span>
                    <ArrowRightIcon size={14} class="updarrow" />
                    <span class="mono nowrap">{toLabel(u)}</span>
                    <KindPill kind={u.kind} />
                    <span class="muted small">{u.released ? ago(u.released) : '—'}</span>
                    <span class="updacts">
                      {r ? (
                        <span class="muted small">{r}</span>
                      ) : (
                        <>
                          <button type="button" class="btn row sm" onClick={() => actions.skip(u)}>
                            Skip
                          </button>
                          <button type="button" class="btn sm" disabled={!!u.blocked} title={u.blocked} onClick={() => setQuery({ c: u.container })}>
                            Update
                          </button>
                        </>
                      )}
                    </span>
                  </div>
                );
              })}
            </div>
          ))}
        </section>

        {data && data.notChecked.length ? <NotCheckedPanel list={data.notChecked} host={host} actions={actions} /> : null}
        <div class="panel updfill" />
      </main>
      {detail ? <UpdatePanel host={host} u={detail} backups={data?.backups} roll={roll.value} onRoll={(v) => (roll.value = v)} actions={actions} busy={running.get(detail.container)} onClose={() => setQuery({ c: null })} /> : null}
    </div>
  );
}

/** "7 updates for 7 containers on homelab-01 · checked today at 04:00 · next check tomorrow at 04:00". */
function headLine(d: UpdatesView, host: string) {
  const images = new Set(d.updates.map((u) => u.to)).size;
  const parts = [d.updates.length ? `${plural(images, 'update')} for ${plural(d.updates.length, 'container')} on ${host}` : `No updates on ${host}`];
  if (d.checking) parts.push('checking now…');
  else if (d.at) parts.push(`checked ${when(d.at)}`);
  else parts.push('not checked yet');
  if (d.next) parts.push(`next check ${when(d.next)}`);
  return parts.join(' · ');
}

export function KindPill({ kind }: { kind: ImageUpdate['kind'] }) {
  return <span class={'kpill ' + kind}>{KINDS[kind].label}</span>;
}

function NotCheckedPanel({ list, actions }: { list: NotChecked[]; host: string; actions: Actions }) {
  return (
    <section aria-label="Skipped and not checked" class="panel updother">
      <div class="updotherhead">
        Skipped and not checked <span class="mono muted">{list.length}</span>
      </div>
      {list.map((n) => (
        <div key={n.container + n.reason} class="updotherrow">
          <b>{n.container}</b>
          <span class="mono muted" title={n.image}>
            {n.image.length > 36 ? n.image.slice(0, 34) + '…' : n.image}
          </span>
          <span class="muted small">{whyNotChecked(n)}</span>
          <span class="r">
            {n.reason === 'skipped' ? (
              <button type="button" class="linkbtn" onClick={() => actions.unskip(n.image)}>
                Undo
              </button>
            ) : n.reason === 'pinned' && n.project && /:[^/@]+@/.test(n.image) ? (
              <button type="button" class="linkbtn" onClick={() => actions.unpin(n.container)}>
                Unpin
              </button>
            ) : null}
          </span>
        </div>
      ))}
    </section>
  );
}

export function useNotes(host: string, u: ImageUpdate | undefined) {
  const [notes, setNotes] = useState<ReleaseNotes | null | undefined>(undefined);
  useEffect(() => {
    setNotes(undefined);
    if (!u || !u.source) return void setNotes(null);
    let alive = true;
    releaseNotes(host, u).then((n) => alive && setNotes(n));
    return () => {
      alive = false;
    };
  }, [host, u?.container, u?.to, u?.availableDigest]);
  return notes;
}

function UpdatePanel(p: { host: string; u: ImageUpdate; backups?: string; roll: boolean; onRoll: (v: boolean) => void; actions: Actions; busy?: string; onClose: () => void }) {
  const { u } = p;
  const [from, to] = versionPair(u);
  const notes = useNotes(p.host, u);
  const warn = updateWarning(u, p.backups);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !document.querySelector('.overlay, .menu')) p.onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [p.onClose]);
  return (
    <aside aria-label={`Update ${u.container}`} class="panel updside">
      <div class="updsec updtop">
        <span class="updsidehead">
          <h2>Update {u.container}</h2>
          <KindPill kind={u.kind} />
          <button type="button" class="x" onClick={p.onClose} aria-label="Close">
            <CloseIcon />
          </button>
        </span>
        <span class="updvers mono">
          <span class="muted">{from}</span>
          <ArrowRightIcon size={16} />
          <span>{to}</span>
        </span>
        <span class="muted small">{kindSub(u)}</span>
      </div>
      <div class="updsec">
        <span class="updlabel">What happens</span>
        {updateSteps(u).map((s, i) => (
          <span key={i} class="updstep">
            <span class="n">{i + 1}</span>
            <span class="t">
              <span>{s.text}</span>
              {s.diff ? <DiffBox diff={s.diff} /> : null}
            </span>
          </span>
        ))}
        {warn ? <span class="updwarn">{warn}</span> : null}
        {u.blocked ? <span class="updwarn red">{u.blocked}</span> : null}
      </div>
      {notes ? (
        <div class="updsec">
          <span class="updnoteshead">
            <span class="updlabel">Release notes</span>
            <a href={notes.url} target="_blank" rel="noopener noreferrer">
              Full notes <ExternalIcon size={12} />
            </a>
          </span>
          <span class="updnotes">{notes.text}</span>
        </div>
      ) : null}
      <label class="updroll">
        <input type="checkbox" checked={p.roll} onChange={(e) => p.onRoll((e.target as HTMLInputElement).checked)} />
        <span>
          <span>Roll back if it doesn’t come up healthy</span>
          <span class="muted small">Uses the container’s health check, or “still running” if it has none. The old image is kept 7 days.</span>
        </span>
      </label>
      <div class="grow" />
      <div class="updfoot">
        <Button variant="ghost" onClick={() => p.actions.skip(u)} disabled={!!p.busy}>
          Skip this version
        </Button>
        <Button variant="primary" busy={!!p.busy} disabled={!!u.blocked} onClick={() => p.actions.apply([u], p.roll)}>
          Update {u.container}
        </Button>
      </div>
    </aside>
  );
}

export function DiffBox({ diff }: { diff: NonNullable<ImageUpdate['diff']> }) {
  return (
    <span class="upddiff">
      <span class="muted">
        {diff.file} · line {diff.line}
      </span>
      <span class="del">- {diff.old.trim()}</span>
      <span class="add">+ {diff.new.trim()}</span>
    </span>
  );
}

// ---- actions ----

export interface Actions {
  check: () => Promise<unknown>;
  skip: (u: ImageUpdate) => Promise<unknown>;
  unskip: (image: string) => Promise<unknown>;
  unpin: (container: string) => Promise<unknown>;
  apply: (list: ImageUpdate[], rollback: boolean) => Promise<unknown>;
  confirm: (list: ImageUpdate[], rollback: boolean, project?: string) => void;
  rollBack: (container: string, label: string) => void;
}

const failed = (title: string) => (e: unknown) => notify.err(title, (e as ApiError).message);

export function useActions(host: string, reload: () => void): Actions {
  const apply = (list: ImageUpdate[], rollback: boolean) =>
    applyUpdates(
      host,
      list.map((u) => ({ container: u.container, rollback })),
    )
      .then(() => setQuery({ c: null }))
      .catch(failed("Couldn't start the update"));
  return {
    check: () => checkNow(host).catch(failed("Couldn't start the check")),
    skip: (u) =>
      skipUpdate(host, u.container)
        .then(() => {
          setQuery({ c: null });
          notify.info(`Skipped ${u.available}`, `${u.container} is offered the next version after it.`);
          reload();
        })
        .catch(failed("Couldn't skip it")),
    unskip: (image) => unskip(host, image).then(reload).catch(failed("Couldn't undo it")),
    unpin: (container) =>
      unpin(host, container)
        .then(() => notify.info(`Unpinned ${container}`, 'Its image line uses the tag now. The next check includes it.'))
        .catch(failed("Couldn't unpin it")),
    apply,
    confirm: (list, rollback, project) =>
      openDialog((close) => (
        <ConfirmDialog
          title={project ? `Update project ${project}` : `Update ${plural(list.length, 'container')}`}
          meta={hostLabel(host)}
          confirmLabel={`Update ${plural(list.length, 'container')}`}
          onClose={close}
          onConfirm={() => apply(list, rollback)}
          note={rollback ? 'Each rolls back on its own if it doesn’t come up healthy.' : undefined}
        >
          <ul class="updconfirm">
            {list.map((u) => (
              <li key={u.container}>
                <b>{u.container}</b> <span class="mono muted">{fromLabel(u)}</span> → <span class="mono">{toLabel(u)}</span> <KindPill kind={u.kind} />
              </li>
            ))}
          </ul>
          <p class="muted small">One at a time, in this order. Database containers are dumped first.</p>
        </ConfirmDialog>
      )),
    rollBack: (container, label) =>
      openDialog((close) => (
        <ConfirmDialog
          title={`Roll back ${container}`}
          meta={hostLabel(host)}
          confirmLabel="Roll back"
          onClose={close}
          onConfirm={() => rollBack(host, container)}
        >
          <p>
            {container} goes back to {label}, with the image Docklet kept. Its compose.yaml gets its old image line back.
          </p>
        </ConfirmDialog>
      )),
  };
}

/** Containers an update job is working on now, with what it's doing. */
export function runningUpdates(host: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const j of Object.values(jobs.value)) {
    if (j.host !== host || j.kind !== 'update' || j.state !== 'running') continue;
    for (const s of (j.result as UpdateJobResult | undefined)?.steps ?? []) {
      if (s.state === 'running') out.set(s.container, s.step ? s.step + '…' : 'Updating…');
      else if (s.state === 'waiting') out.set(s.container, 'Waiting…');
    }
  }
  return out;
}
