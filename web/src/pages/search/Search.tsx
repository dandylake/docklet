// The search page (boards Search results, Search results · data, Mobile · Search):
// what Global search found, grouped by kind, with Best match on top. The header's
// box holds the query on a desktop; on a phone the page has a box of its own.
import type { ComponentChildren } from 'preact';
import { useEffect } from 'preact/hooks';
import { containerHref, manyHosts } from '../../lib/hosts';
import { navigate, setQuery } from '../../lib/router';
import { GROUPS, type GroupKey, type GroupView, type Row, type RowIcon, type SearchView, type Show, appSearch, recentSearches, remember } from '../../lib/search';
import { narrow } from '../../lib/viewport';
import { GlobalSearch } from '../../components/GlobalSearch';
import { ChipRow } from '../../components/ChipRow';
import { Segmented } from '../../components/Segmented';
import { runAction } from '../containers/Containers';
import { isUp } from '../../lib/containers';
import {
  AlertIcon,
  BindMountIcon,
  BoxIcon,
  DiskIcon,
  FolderIcon,
  HistoryIcon,
  LayersIcon,
  ListIcon,
  NetworkIcon,
  PlainFileIcon,
  SearchIcon,
  TemplateIcon,
} from '../../components/icons';

const ICON: Record<RowIcon, (p: { size?: number }) => ComponentChildren> = {
  container: BoxIcon,
  image: LayersIcon,
  volume: DiskIcon,
  bind: BindMountIcon,
  network: NetworkIcon,
  file: PlainFileIcon,
  folder: FolderIcon,
  template: TemplateIcon,
};
const FACET_ICON: Record<Show, RowIcon | 'all'> = { all: 'all', containers: 'container', images: 'image', volumes: 'volume', networks: 'network', data: 'file', templates: 'template' };
/** Paths and image references read best in the mono face. */
const MONO: Partial<Record<RowIcon, true>> = { image: true, volume: true, bind: true, file: true, folder: true };
/** Containers and folders get the blue icon tile. */
const BLUE: Partial<Record<RowIcon, true>> = { container: true, folder: true };

/** text with each place it holds q marked. */
export function Marked(props: { text: string; q: string }) {
  const { text } = props;
  const q = props.q.trim().toLowerCase();
  if (!q) return <>{text}</>;
  const lo = text.toLowerCase();
  const out: ComponentChildren[] = [];
  let i = 0;
  for (let j = lo.indexOf(q); j >= 0; j = lo.indexOf(q, i)) {
    if (j > i) out.push(text.slice(i, j));
    out.push(<mark key={j}>{text.slice(j, j + q.length)}</mark>);
    i = j + q.length;
  }
  if (i < text.length) out.push(text.slice(i));
  return <>{out}</>;
}

const show = (v: Show) => setQuery({ show: v === 'all' ? null : v });
const setContents = (on: boolean) => setQuery({ contents: on ? '1' : null });

function Tile(props: { icon: RowIcon; size: number }) {
  const I = ICON[props.icon];
  return (
    <span class={'sr-tile' + (BLUE[props.icon] ? ' blue' : '')}>
      <I size={props.size} />
    </span>
  );
}

function Status(props: { r: Row }) {
  const st = props.r.status;
  if (!st) return null;
  return <span class={`sr-status ${st.tone}`}>● {st.word}</span>;
}

function Lines(props: { r: Row; q: string }) {
  if (!props.r.lines?.length) return null;
  return (
    <div class="sr-lines">
      {props.r.lines.map((l) => (
        <div key={l.n}>
          <span class="n">{l.n}</span>
          <span class="t">
            <Marked text={l.text} q={props.q} />
          </span>
        </div>
      ))}
    </div>
  );
}

const hostsWord = (v: SearchView) => {
  const on = v.hosts.filter((h) => h.on);
  return on.length === 1 ? on[0].name : `${on.length} hosts`;
};

function summary(v: SearchView) {
  const p = v.params;
  const what = 'names, images, mount paths, ' + (p.contents ? 'file names and contents' : 'file names');
  const time = v.searching ? 'searching files…' : v.tookMs != null ? `${Math.max(0.1, v.tookMs / 1000).toFixed(1)} s` : '';
  return [`${v.total} ${v.total === 1 ? 'result' : 'results'} on ${hostsWord(v)}`, what, time].filter(Boolean).join(' · ');
}

/** The Data group's foot: what a host couldn't search, and the offer to look inside files. */
function DataFoot(props: { g: GroupView; contents: boolean; phone?: boolean }) {
  return (
    <>
      {props.g.notes.map((n) => (
        <div key={n} class="sr-note">
          {props.phone ? null : <AlertIcon size={14} />}
          {n}
        </div>
      ))}
      {props.contents ? null : (
        <button type="button" class="sr-offer" onClick={() => setContents(true)}>
          <SearchIcon size={props.phone ? 16 : 14} />
          Also search inside text files
        </button>
      )}
    </>
  );
}

const DATA_SEG = [
  { value: 'names' as const, label: 'Names' },
  { value: 'contents' as const, label: 'Names and contents' },
];

function DataSwitch(props: { contents: boolean }) {
  return <Segmented label="Match" small value={props.contents ? 'contents' : 'names'} options={DATA_SEG} onChange={(v) => setContents(v === 'contents')} />;
}

export function SearchPage() {
  const s = appSearch();
  useEffect(() => s.load(), []);
  const v = s.view.value;
  // Keep the highlighted row in view as the arrows move it.
  const active = Math.min(s.active.value, v.flat.length - 1);
  useEffect(() => {
    document.getElementById(`sr-${active}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [active]);
  return narrow.value ? <PhoneSearch v={v} /> : <WideSearch v={v} active={active} />;
}

// ---- desktop ----

function WideSearch(props: { v: SearchView; active: number }) {
  const { v } = props;
  const p = v.params;
  const s = appSearch();
  let index = 0;
  return (
    <div class="srpage">
      <aside class="sr-side">
        <nav class="panel sr-show" aria-label="Result types">
          <span class="sr-cap">Show</span>
          {v.facets.map((f) => {
            const ic = FACET_ICON[f.key];
            const I = ic === 'all' ? ListIcon : ICON[ic];
            return (
              <button key={f.key} type="button" aria-pressed={p.show === f.key} class={f.count ? '' : 'none'} onClick={() => show(f.key)}>
                <I size={15} />
                <span class="l">{f.label}</span>
                <span class="c">{f.count}</span>
              </button>
            );
          })}
        </nav>
        {manyHosts() ? (
          <section class="panel sr-opts" aria-label="Hosts">
            <span class="sr-cap">Hosts</span>
            {v.hosts.map((h) => (
              <label key={h.id} class={h.away ? 'off' : ''}>
                <input type="checkbox" checked={h.on} disabled={h.away} onChange={() => s.toggleHost(h.id)} />
                <span class={'dot ' + (h.away ? 'away' : '')} />
                <span class="l">{h.name}</span>
                <span class="c">{h.away ? 'offline' : h.count}</span>
              </label>
            ))}
          </section>
        ) : null}
        <section class="panel sr-opts" aria-label="Data options">
          <span class="sr-cap">Data</span>
          <label class="off">
            <input type="checkbox" checked disabled />
            File and folder names
          </label>
          <label>
            <input type="checkbox" checked={p.contents} onChange={(e) => setContents(e.currentTarget.checked)} />
            Inside text files
          </label>
          <label>
            <input type="checkbox" checked={p.hidden} onChange={(e) => setQuery({ hidden: e.currentTarget.checked ? '1' : null })} />
            Hidden files
          </label>
          <span class="sr-hint">Searches host folders and volumes on each host. Text files up to 1 MB. For a container's own files, use Files › Subfolders.</span>
        </section>
        <section class="panel sr-recent" aria-label="Recent searches">
          <span class="sr-cap">Recent</span>
          {recentSearches.value.length ? (
            recentSearches.value.map((r) => (
              <button key={r} type="button" onClick={() => setQuery({ q: r })}>
                <HistoryIcon size={13} />
                {r}
              </button>
            ))
          ) : (
            <span class="sr-hint">Searches you open a result from show here.</span>
          )}
        </section>
      </aside>

      <div class="sr-main" id="sr-results">
        {v.tooShort ? (
          <div class="panel sr-head">
            <span class="sr-title">
              <h1>Search</h1>
              <span>Type two or more characters in the box above to search containers, images, volumes, networks, files and templates on every host.</span>
            </span>
          </div>
        ) : (
          <>
            <div class="panel sr-head">
              <span class="sr-title">
                <h1>Results for “{p.q.trim()}”</h1>
                <span>{summary(v)}</span>
              </span>
              {p.show === 'data' ? <DataSwitch contents={p.contents} /> : null}
              <span class="sr-keys">
                <span class="kbd">↑↓</span>move<span class="kbd">↵</span>open
              </span>
            </div>
            {v.best ? <WideBest r={v.best} q={p.q} /> : null}
            {v.groups.map((g) => (
              <section key={g.key} class="panel sr-group" aria-label={g.label}>
                <div class="sr-ghead">
                  <b>{g.label}</b>
                  <span class="c">{g.count}</span>
                  <span class="grow" />
                  {g.more ? (
                    <button type="button" class="sr-link" onClick={() => show(g.key)}>
                      Show all {g.count} →
                    </button>
                  ) : p.show !== 'all' ? (
                    <a class="sr-link" href={pageOf(g.key).page}>
                      {pageOf(g.key).pageLabel} →
                    </a>
                  ) : null}
                </div>
                {g.rows.map((r) => {
                  const i = index++;
                  return <WideRow key={r.id} r={r} q={p.q} i={i} active={i === props.active} />;
                })}
                {g.key === 'data' && !g.count && !v.searching && !g.notes.length ? <div class="sr-none">No file or folder names match.</div> : null}
                {g.key === 'data' ? <DataFoot g={g} contents={p.contents} /> : null}
              </section>
            ))}
            {!v.total && !v.searching ? (
              <div class="panel sr-empty">
                <b>Nothing matches “{p.q.trim()}”</b>
                <span>{p.show === 'all' ? 'Try fewer letters, or part of a name.' : 'Try All, or fewer letters.'}</span>
              </div>
            ) : null}
          </>
        )}
        <div class="panel sr-fill" />
      </div>
    </div>
  );
}

const pageOf = (k: GroupKey) => GROUPS.find((g) => g.key === k)!;

function WideRow(props: { r: Row; q: string; i: number; active: boolean }) {
  const { r, q } = props;
  return (
    <div class="sr-item">
      <a id={`sr-${props.i}`} href={r.href} class="sr-row" aria-selected={props.active} onClick={() => remember(q)}>
        <Tile icon={r.icon} size={15} />
        <span class="sr-text">
          <span class="sr-t1">
            <span class={MONO[r.icon] ? 'sr-name mono' : 'sr-name'}>
              <Marked text={r.title} q={q} />
            </span>
            <Status r={r} />
            {r.tag ? <span class="sr-tag">{r.tag}</span> : null}
          </span>
          <span class="sr-sub">
            <Marked text={r.sub} q={q} />
          </span>
        </span>
        <span class={r.matched === 'contents' ? 'sr-why blue' : 'sr-why'}>{r.matched}</span>
        <span class="sr-meta">{r.meta}</span>
        <span class="sr-host">{r.host ? <i class="dot" /> : null}{r.host ? hostName(r.host) : 'panel'}</span>
      </a>
      <Lines r={r} q={q} />
    </div>
  );
}

const hostName = (id: string) => appSearch().view.value.hosts.find((h) => h.id === id)?.name ?? id;

/** The best match's buttons: Logs, Console (running), Restart or Start, Open. */
function bestActions(r: Row, phone: boolean) {
  const c = r.ctr!;
  const up = isUp(c.kind);
  const tab = (t: string) => containerHref(c.name, t, r.host);
  const acts: { label: string; href?: string; run?: () => void }[] = [{ label: 'Logs', href: r.href }];
  if (!phone && up) acts.push({ label: 'Console', href: tab('console') });
  acts.push({ label: up ? 'Restart' : 'Start', run: () => void runAction(r.host!, c, up ? 'restart' : 'start') });
  acts.push({ label: 'Open', href: tab('details') });
  return acts;
}

function WideBest(props: { r: Row; q: string }) {
  const { r, q } = props;
  return (
    <section class="panel sr-best" aria-label="Best match">
      <Tile icon="container" size={20} />
      <span class="sr-text">
        <span class="sr-cap">Best match · container</span>
        <span class="sr-t1">
          <span class="sr-bname">
            <Marked text={r.title} q={q} />
          </span>
          <Status r={r} />
        </span>
        <span class="sr-bsub">{[r.sub, r.meta, hostName(r.host!)].filter(Boolean).join(' · ')}</span>
      </span>
      {bestActions(r, false).map((a) =>
        a.href ? (
          <a key={a.label} class="btn" href={a.href} onClick={() => remember(q)}>
            {a.label}
          </a>
        ) : (
          <button key={a.label} type="button" class="btn" onClick={a.run}>
            {a.label}
          </button>
        ),
      )}
    </section>
  );
}

// ---- phone ----

/** A long path keeps its end, where the name is. */
const shortPath = (t: string) => (t.length > 34 && t[0] === '/' ? '…' + t.slice(t.length - 33) : t);

function PhoneSearch(props: { v: SearchView }) {
  const { v } = props;
  const p = v.params;
  // Back to where the search was opened from; a search opened by its address goes Home.
  const cancel = () => (history.length > 1 ? history.back() : navigate('/'));
  const searched = v.hosts.filter((h) => h.on).map((h) => h.name);
  return (
    <div class="msrpage">
      <header class="msr-head">
        <div class="msr-bar">
          <GlobalSearch phone />
          <button type="button" class="mcancel" onClick={cancel}>
            Cancel
          </button>
        </div>
        {v.tooShort ? null : <ChipRow label="Result types" value={p.show} options={v.facets.map((f) => ({ value: f.key, label: f.short, count: f.count }))} onChange={show} />}
        {!v.tooShort && p.show === 'data' ? <DataSwitch contents={p.contents} /> : null}
      </header>
      <div class="msr-body" id="sr-results">
        {v.tooShort ? (
          <>
            <p class="msr-sum">Search containers, images, volumes, networks, files and templates on every host.</p>
            {recentSearches.value.length ? (
              <>
                <span class="msr-cap">Recent</span>
                <div class="msr-card">
                  {recentSearches.value.map((r) => (
                    <button key={r} type="button" class="msr-recent" onClick={() => setQuery({ q: r })}>
                      <HistoryIcon size={15} />
                      {r}
                    </button>
                  ))}
                </div>
              </>
            ) : null}
          </>
        ) : (
          <>
            <p class="msr-sum">
              {v.total} {v.total === 1 ? 'result' : 'results'} on {hostsWord(v)}
              {p.show === 'data' ? (p.contents ? ' · names and contents' : ' · file and folder names') : ''}
              {v.searching ? ' · searching files…' : ''}
            </p>
            {v.best ? <PhoneBest r={v.best} q={p.q} /> : null}
            {v.groups.map((g) => (
              <section key={g.key} aria-label={g.label}>
                <span class="msr-cap">
                  <span>
                    {g.label} <span class="c">{g.count}</span>
                  </span>
                  {g.more ? (
                    <button type="button" onClick={() => show(g.key)}>
                      See all
                    </button>
                  ) : null}
                </span>
                <div class="msr-card">
                  {g.rows.map((r) => (
                    <PhoneRow key={r.id} r={r} q={p.q} />
                  ))}
                  {g.key === 'data' && !g.count && !v.searching && !g.notes.length ? <div class="sr-none">No file or folder names match.</div> : null}
                  {g.key === 'data' ? <DataFoot g={g} contents={p.contents} phone /> : null}
                </div>
              </section>
            ))}
            {!v.total && !v.searching ? (
              <div class="msr-empty">
                <b>Nothing matches “{p.q.trim()}”</b>
                <span>Try fewer letters, or part of a name.</span>
              </div>
            ) : null}
            {searched.length ? <p class="msr-foot">Searched {searched.join(' and ')} · host folders and volumes for data</p> : null}
          </>
        )}
      </div>
    </div>
  );
}

function PhoneRow(props: { r: Row; q: string }) {
  const { r, q } = props;
  return (
    <a href={r.href} class="msr-row" onClick={() => remember(q)}>
      <span class="msr-line">
        <Tile icon={r.icon} size={18} />
        <span class="sr-text">
          <span class="sr-t1">
            <span class={MONO[r.icon] ? 'sr-name mono' : 'sr-name'}>
              <Marked text={MONO[r.icon] ? shortPath(r.title) : r.title} q={q} />
            </span>
            {r.tag ? <span class="sr-tag">{r.tag}</span> : null}
          </span>
          <span class="sr-sub">
            <Marked text={r.sub} q={q} />
          </span>
          <span class="msr-facts">
            <span class={r.matched === 'contents' ? 'sr-why blue' : 'sr-why'}>{r.matched}</span>
            {r.host && manyHosts() ? <span>{hostName(r.host)}</span> : null}
            <Status r={r} />
          </span>
        </span>
        <span class="sr-meta">{r.meta.split(' · ')[0]}</span>
      </span>
      <Lines r={r} q={q} />
    </a>
  );
}

function PhoneBest(props: { r: Row; q: string }) {
  const { r, q } = props;
  return (
    <section class="msr-best" aria-label="Best match">
      <span class="msr-cap0">Best match</span>
      <span class="msr-line">
        <Tile icon="container" size={22} />
        <span class="sr-text">
          <span class="sr-t1">
            <span class="sr-bname">
              <Marked text={r.title} q={q} />
            </span>
            <Status r={r} />
          </span>
          <span class="sr-bsub">{[r.sub, r.meta].filter(Boolean).join(' · ')}</span>
        </span>
      </span>
      <div class="msr-acts">
        {bestActions(r, true).map((a) =>
          a.href ? (
            <a key={a.label} href={a.href} onClick={() => remember(q)}>
              {a.label}
            </a>
          ) : (
            <button key={a.label} type="button" onClick={a.run}>
              {a.label}
            </button>
          ),
        )}
      </div>
    </section>
  );
}
