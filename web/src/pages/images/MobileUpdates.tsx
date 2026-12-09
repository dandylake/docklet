// Updates on a phone (m41, m42): the new builds to do together in a card, then a
// card per project, and the update sheet (?c=grafana) with what happens.
import { useSignal } from '@preact/signals';
import type { ApiError } from '../../lib/api';
import { withHost } from '../../lib/hosts';
import { ago, plural } from '../../lib/format';
import { setQuery, query } from '../../lib/router';
import { type ImageUpdate, type UpdatesView, groupByProject, kindSub, updateSteps, updateWarning, when, whyNotChecked } from '../../lib/updates';
import { ChipRow } from '../../components/ChipRow';
import { GroupList } from '../../components/GroupList';
import { MobilePage } from '../../components/MobilePage';
import { Sheet } from '../../components/Sheet';
import { LoadError } from '../../components/States';
import { Button } from '../../components/Button';
import { ExternalIcon } from '../../components/icons';
import { type Actions, KindPill, useNotes } from './Updates';

type Filter = 'all' | 'build' | 'new';

export function MobileUpdates(p: { host: string; data?: UpdatesView; error?: ApiError; reload: () => void; filter: string; actions: Actions; running: Map<string, string> }) {
  const { data } = p;
  const filter = (p.filter as Filter) || 'all';
  const roll = useSignal(true);
  const picked = query.value.get('c');
  const all = data?.updates ?? [];
  const counts = { all: all.length, build: all.filter((u) => u.kind === 'build').length, new: all.filter((u) => u.kind !== 'build').length };
  const visible = all.filter((u) => filter === 'all' || (filter === 'build' ? u.kind === 'build' : u.kind !== 'build'));
  const builds = all.filter((u) => u.kind === 'build' && !u.blocked);
  const sub = !data ? ' ' : data.checking ? 'Checking now…' : data.at ? `${all.length} available · checked ${when(data.at)}` : 'Not checked yet';
  const detail = picked ? all.find((u) => u.container === picked) : undefined;

  return (
    <MobilePage
      title="Updates"
      sub={sub}
      back={{ href: withHost('/images', p.host), label: 'Images' }}
      class="mupd"
      below={
        <ChipRow
          label="Filter"
          value={filter}
          onChange={(v) => setQuery({ filter: v === 'all' ? null : v })}
          options={[
            { value: 'all', label: 'All', count: counts.all },
            { value: 'build', label: 'Same tag', count: counts.build },
            { value: 'new', label: 'New version', count: counts.new },
          ]}
        />
      }
    >
      {p.error && !data ? <LoadError title="Couldn't load image updates" message={p.error.message} onRetry={p.reload} /> : null}
      {data?.recent ? (
        <div class="mupdcard green">
          <span class="mupdcardtext">
            <b>
              {data.recent.container} was updated {ago(data.recent.at)}
            </b>
            <span>
              {data.recent.fromLabel} → {data.recent.toLabel}, healthy since.
            </span>
          </span>
          <button type="button" class="mupdbtn" onClick={() => p.actions.rollBack(data.recent!.container, data.recent!.fromLabel)}>
            Roll back
          </button>
        </div>
      ) : null}
      {builds.length > 1 && filter !== 'new' ? (
        <div class="mupdcard green">
          <span class="mupdcardtext">
            <b>{builds.length} are new builds of the tag you use</b>
            <span>Same version line, so they’re safe to do together. Each rolls back if it isn’t healthy in 60 s.</span>
          </span>
          <Button class="mupdbtn" onClick={() => p.actions.apply(builds, true)} busy={builds.some((u) => p.running.has(u.container))}>
            Update {plural(builds.length, 'container')}
          </Button>
        </div>
      ) : null}
      {data && !all.length ? (
        <div class="mupdcard">
          <span class="mupdcardtext">
            <b>{data.at ? 'Everything is up to date' : 'Not checked yet'}</b>
            <span>{data.at ? `${plural(data.upToDate, 'container')} checked ${when(data.at)}.` : 'Docklet checks every day at 04:00.'}</span>
          </span>
          <Button class="mupdbtn" busy={data.checking} onClick={() => p.actions.check()}>
            Check now
          </Button>
        </div>
      ) : null}
      {groupByProject(visible).map((g) => (
        <GroupList key={g.project || '-'} title={g.project || 'Standalone'} summary={plural(g.rows.length, 'update')}>
          {g.rows.map((u) => {
            const r = p.running.get(u.container);
            return (
              <div key={u.container} class="mupdrow">
                <button type="button" class="mupdmain" onClick={() => setQuery({ c: u.container })}>
                  <span class="mupdname">
                    <b>{u.container}</b>
                    <KindPill kind={u.kind} />
                  </span>
                  <span class="mupdvers mono">
                    <span class="muted">{u.current}</span>
                    <span class="faint">→</span>
                    <span>{u.available}</span>
                  </span>
                  <span class="muted small">{r ?? (u.released ? `Released ${ago(u.released)}` : u.image)}</span>
                </button>
                <button type="button" class="mupdbtn sm" disabled={!!r} onClick={() => setQuery({ c: u.container })}>
                  Update
                </button>
              </div>
            );
          })}
        </GroupList>
      ))}
      {data?.notChecked.length ? (
        <GroupList title="Skipped and not checked">
          {data.notChecked.map((n) => (
            <div key={n.container + n.reason} class="mupdother">
              <span>
                <b>{n.container}</b>
                <span class="muted small">{whyNotChecked(n)}</span>
              </span>
              {n.reason === 'skipped' ? (
                <button type="button" class="mupdlink" onClick={() => p.actions.unskip(n.image)}>
                  Undo
                </button>
              ) : n.reason === 'pinned' && n.project && /:[^/@]+@/.test(n.image) ? (
                <button type="button" class="mupdlink" onClick={() => p.actions.unpin(n.container)}>
                  Unpin
                </button>
              ) : null}
            </div>
          ))}
        </GroupList>
      ) : null}
      {detail ? <UpdateSheet host={p.host} u={detail} backups={data?.backups} roll={roll.value} onRoll={(v) => (roll.value = v)} actions={p.actions} busy={p.running.get(detail.container)} /> : null}
    </MobilePage>
  );
}

function UpdateSheet(p: { host: string; u: ImageUpdate; backups?: string; roll: boolean; onRoll: (v: boolean) => void; actions: Actions; busy?: string }) {
  const { u } = p;
  const notes = useNotes(p.host, u);
  const close = () => setQuery({ c: null });
  // The phone folds recreate and the health wait into one step, and leaves out the kept image.
  const steps = updateSteps(u).slice(0, -1);
  const recreate = steps.findIndex((s) => s.text.startsWith('Recreate'));
  if (u.kind !== 'build' && recreate >= 0) {
    steps.splice(recreate, 2, { text: `Recreate ${u.container} and wait until it’s healthy` });
  }
  const warn = updateWarning(u, p.backups);
  return (
    <Sheet label={`Update ${u.container}`} onClose={close} class="tall mupdsheet">
      <div class="mupdsheetbody">
        <span class="mupdtop">
          <span class="mupdname">
            <b>Update {u.container}</b>
            <KindPill kind={u.kind} />
          </span>
          <span class="mupdvers big mono">
            <span class="muted">{u.current}</span>
            <span class="faint">→</span>
            <span>{u.available}</span>
          </span>
          <span class="muted small">{kindSub(u)}</span>
        </span>
        <div class="mupdbox">
          <span class="updlabel">What happens</span>
          {steps.map((s, i) => (
            <span key={i} class="updstep m">
              <span class="n">{i + 1}</span>
              <span class="t">
                <span>{s.text}</span>
                {s.diff ? (
                  <span class="upddiff m">
                    <span class="del">- {s.diff.old.trim()}</span>
                    <span class="add">+ {s.diff.new.trim()}</span>
                  </span>
                ) : null}
              </span>
            </span>
          ))}
          {warn ? <span class="updwarn">{warn}</span> : null}
          {u.blocked ? <span class="updwarn red">{u.blocked}</span> : null}
        </div>
        {notes ? (
          <div class="mupdbox">
            <span class="updnoteshead">
              <span class="updlabel">Release notes</span>
              <a href={notes.url} target="_blank" rel="noopener noreferrer">
                Full notes <ExternalIcon size={12} />
              </a>
            </span>
            <span class="updnotes m">{notes.text}</span>
          </div>
        ) : null}
        <div class="mupdbox mupdroll">
          <span>
            <span>Roll back if not healthy in 60 s</span>
            <span class="muted small">The old image is kept 7 days</span>
          </span>
          <button type="button" role="switch" class="mswitch" aria-checked={p.roll} aria-label="Roll back if not healthy in 60 s" onClick={() => p.onRoll(!p.roll)}>
            <span />
          </button>
        </div>
      </div>
      <div class="mupdsheetfoot">
        <Button variant="primary" class="mupdgo" busy={!!p.busy} disabled={!!u.blocked} onClick={() => p.actions.apply([u], p.roll)}>
          Update {u.container}
        </Button>
        <span>
          <button type="button" class="mupdbtn" onClick={() => p.actions.skip(u)}>
            Skip this version
          </button>
          <button type="button" class="mupdbtn" onClick={close}>
            Not now
          </button>
        </span>
      </div>
    </Sheet>
  );
}
