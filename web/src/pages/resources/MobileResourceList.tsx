// Images, Volumes and Networks on a phone (boards Mobile · Images, Volumes and
// Networks): one list, configured by each page. A header with a back link to More
// and New or Pull, a search box, All / In use / Unused chips, a callout card about
// what can be freed, and grouped rows. Tapping a row opens its details sheet (the
// desktop inspect panel's facts and actions), through ?inspect= as on desktop, so a
// link opens the same thing on either layout. A row with an href goes there
// instead and keeps a chevron button for its details.
import type { ComponentChildren } from 'preact';
import { query, setQuery } from '../../lib/router';
import { hostLabel } from '../../lib/hosts';
import type { HostList } from '../../lib/useHostList';
import { HeadButton, MobilePage, MobileSearch } from '../../components/MobilePage';
import { ChipRow } from '../../components/ChipRow';
import { GroupList } from '../../components/GroupList';
import { DockerUnreachable, LoadError } from '../../components/States';
import { ChevronRight } from '../../components/icons';

export type ResFilter = 'all' | 'inuse' | 'unused';

export interface ResRow {
  key: string;
  name: ComponentChildren;
  /** The plain name, for labels. */
  label: string;
  tag?: { text: string; amber?: boolean };
  sub: ComponentChildren;
  /** Right of the row: a size or a count. */
  meta?: ComponentChildren;
  unused: boolean;
  /** Amber tile and figure: unused and worth a look. */
  warn?: boolean;
  /** Lowercase text the search box matches. */
  find: string;
  /** Where a tap goes instead of the details sheet: an in-use volume opens in Files. */
  href?: string;
}

export interface ResGroup {
  key: string;
  title: string;
  note?: ComponentChildren;
  rows: ResRow[];
}

export interface Callout {
  title: ComponentChildren;
  text: ComponentChildren;
  action: string;
  onAction: () => void;
}

export interface MobileResourceListProps {
  title: string;
  /** Plural and lowercase: "images". */
  noun: string;
  host: string;
  sub?: ComponentChildren;
  action: { label: string; onClick: () => void };
  /** Above the list, on the All filter: Images' link to Updates. */
  top?: ComponentChildren;
  search: { label: string; placeholder: string };
  icon: ComponentChildren;
  list: HostList<unknown>;
  /** undefined while loading. */
  groups?: ResGroup[];
  reload: () => void;
  callout?: Callout;
  /** Shown when there are none at all. */
  empty: ComponentChildren;
  foot?: ComponentChildren;
  /** The details sheet, when ?inspect= names a row. */
  children?: ComponentChildren;
}

const CHIPS: { value: ResFilter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'inuse', label: 'In use' },
  { value: 'unused', label: 'Unused' },
];

export const filterOf = (): ResFilter => {
  const f = query.value.get('filter');
  return f === 'inuse' || f === 'unused' ? f : 'all';
};

export function MobileResourceList(p: MobileResourceListProps) {
  const filter = filterOf();
  const text = query.value.get('q') ?? '';
  const s = text.trim().toLowerCase();
  const all = p.groups?.flatMap((g) => g.rows);
  const counts = { all: all?.length ?? 0, inuse: 0, unused: 0 };
  for (const r of all ?? []) counts[r.unused ? 'unused' : 'inuse']++;
  const keep = (r: ResRow) => (filter === 'all' || (filter === 'unused') === r.unused) && (!s || r.find.includes(s));
  const groups = p.groups?.map((g) => ({ ...g, rows: g.rows.filter(keep) })).filter((g) => g.rows.length);

  let body: ComponentChildren;
  if (p.list.unreachable) body = <DockerUnreachable host={hostLabel(p.host)} error={p.list.error?.message} onRetry={p.reload} />;
  else if (p.list.error && !p.groups) body = <LoadError title={`Couldn't load ${p.noun}`} message={p.list.error.message} onRetry={p.reload} />;
  else if (!groups) body = <p class="mempty mpad">Loading {p.noun}…</p>;
  else if (!all!.length) body = p.empty;
  else if (!groups.length) {
    body = (
      <div class="mnone">
        <b>Nothing matches</b>
        <button type="button" class="mtextbtn" onClick={() => setQuery({ filter: null, q: null })}>
          Clear the filters
        </button>
      </div>
    );
  } else {
    body = (
      <>
        {filter === 'all' && !s ? p.top : null}
        {p.callout && filter === 'all' && !s ? (
          <div class="mcallout">
            <span>
              <b>{p.callout.title}</b>
              <span>{p.callout.text}</span>
            </span>
            <button type="button" class="mhbtn" onClick={p.callout.onAction}>
              {p.callout.action}
            </button>
          </div>
        ) : null}
        {groups.map((g) => (
          <GroupList key={g.key} title={g.title} note={g.note}>
            {g.rows.map((r) => (
              <Row key={r.key} r={r} icon={p.icon} />
            ))}
          </GroupList>
        ))}
      </>
    );
  }

  return (
    <MobilePage
      title={p.title}
      sub={p.sub}
      back={{ href: '/more', label: 'More' }}
      class="mrespg"
      actions={<HeadButton onClick={p.action.onClick}>{p.action.label}</HeadButton>}
      below={
        <>
          <MobileSearch label={p.search.label} placeholder={p.search.placeholder} value={text} onValue={(v) => setQuery({ q: v || null })} />
          <ChipRow
            label="Filter"
            value={filter}
            onChange={(v) => setQuery({ filter: v === 'all' ? null : v })}
            options={CHIPS.map((c) => ({ ...c, count: all ? counts[c.value] : undefined, tone: c.value === 'unused' ? ('amber' as const) : undefined }))}
          />
        </>
      }
    >
      {body}
      {p.foot && !p.list.unreachable ? <p class="mresfoot">{p.foot}</p> : null}
      {p.children}
    </MobilePage>
  );
}

function Row({ r, icon }: { r: ResRow; icon: ComponentChildren }) {
  const open = () => setQuery({ inspect: r.key });
  const body = (
    <>
      <span class={'mrestile' + (r.warn ? ' amber' : '')}>{icon}</span>
      <span class="mrestext">
        <span class="mresname">
          <span class="mono">{r.name}</span>
          {r.tag ? <span class={'mrestag' + (r.tag.amber ? ' amber' : '')}>{r.tag.text}</span> : null}
        </span>
        <span class="mressub">{r.sub}</span>
      </span>
      {r.meta != null ? <span class={'mresmeta mono' + (r.warn ? ' amber' : '')}>{r.meta}</span> : null}
    </>
  );
  if (r.href) {
    return (
      <div class="mresrow">
        <a class="mresmain" href={r.href}>
          {body}
        </a>
        <button type="button" class="mresgo" aria-label={`Details of ${r.label}`} onClick={open}>
          <ChevronRight size={16} />
        </button>
      </div>
    );
  }
  return (
    <div class="mresrow">
      <button type="button" class="mresmain" aria-haspopup="dialog" onClick={open}>
        {body}
        <span class="mresgo" aria-hidden="true">
          <ChevronRight size={16} />
        </span>
      </button>
    </div>
  );
}
