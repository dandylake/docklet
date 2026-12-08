// Settings · Activity log (board 15): every sign-in and every change made through
// Docklet, newest first, filtered by type, host, time and text, and exported as CSV.
// The filters live in the URL so a filtered view can be shared or reloaded.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError } from '../../lib/api';
import {
  type ActivityEntry,
  type ActivityPage,
  type Filters,
  type Range,
  DEFAULT_RANGE,
  RANGES,
  TYPES,
  csvUrl,
  factsText,
  loadActivity,
  resultTone,
  targetText,
  typeLabel,
  when,
  whoText,
} from '../../lib/activity';
import { fullTime, int } from '../../lib/format';
import { useDebounced, useDelayed } from '../../lib/hooks';
import { query, setQuery } from '../../lib/router';
import { startDownload } from '../../lib/files';
import { Button } from '../../components/Button';
import { ErrorAlert } from '../../components/form';
import { MenuButton } from '../../components/Menu';
import { Segmented } from '../../components/Segmented';
import { Skeleton } from '../../components/Table';
import { ChevronDown, CloseIcon, SearchIcon } from '../../components/icons';

function filtersFrom(q: URLSearchParams): Filters {
  const range = q.get('range') as Range | null;
  return {
    type: TYPES.some((t) => t.value === q.get('type')) ? (q.get('type') ?? '') : '',
    host: q.get('host') ?? '',
    range: range && RANGES.some((r) => r.value === range) ? range : DEFAULT_RANGE,
    q: q.get('q') ?? '',
  };
}

const message = (e: unknown) => (e instanceof ApiError ? e.message : 'The panel didn’t answer.');

/**
 * The log for the filters in the URL: the first page, Show more, and the search
 * text, which updates the URL once typing stops.
 */
export function useActivity() {
  const f = filtersFrom(query.value);
  const key = JSON.stringify(f);
  const [text, setText] = useState(f.q);
  const [page, setPage] = useState<ActivityPage | null>(null);
  const [loading, setLoading] = useState(true);
  const [more, setMore] = useState(false);
  const [err, setErr] = useState('');
  // The time the list was loaded at: "Last 7 days" stays the same 7 days while paging.
  const at = useRef(Date.now());
  const late = useDelayed(loading && !page);

  useEffect(() => {
    const ac = new AbortController();
    at.current = Date.now();
    setLoading(true);
    setErr('');
    loadActivity(f, undefined, ac.signal, at.current)
      .then((p) => setPage(p))
      .catch((e) => !ac.signal.aborted && setErr('Couldn’t load the activity log. ' + message(e)))
      .finally(() => !ac.signal.aborted && setLoading(false));
    return () => ac.abort();
  }, [key]);

  // The URL is the filter; typing updates it once the typing stops.
  const pushText = useDebounced(() => setQuery({ q: text.trim() }), 250);
  useEffect(() => {
    if (f.q !== text.trim()) setText(f.q); // Back, or Clear filters
  }, [f.q]);
  const type = (text: string) => {
    setText(text);
    pushText();
  };

  const showMore = async () => {
    if (!page?.next) return;
    setMore(true);
    try {
      const p = await loadActivity(f, page.next, undefined, at.current);
      setPage({ ...p, entries: [...page.entries, ...p.entries] });
    } catch (e) {
      setErr('Couldn’t load more entries. ' + message(e));
    } finally {
      setMore(false);
    }
  };

  const filtered = !!(f.type || f.host || f.q || f.range !== DEFAULT_RANGE);
  return { f, text, type, page, loading, late, more, err, showMore, filtered };
}

export function Activity() {
  const { f, text, type, page, loading, late, more, err, showMore, filtered } = useActivity();
  const hosts = page?.hosts ?? [];
  const range = RANGES.find((r) => r.value === f.range)!;

  return (
    <section class="sbox flush alog" aria-label="Activity log">
      <div class="shead">
        <div>
          <h2>Activity log</h2>
          <span>Every sign-in and every change made through Docklet, newest first.</span>
        </div>
        <Button onClick={() => startDownload(csvUrl(f))}>Export CSV</Button>
      </div>
      <div class="alogbar">
        <label class="filterbox">
          <SearchIcon size={13} />
          <input
            aria-label="Search activity"
            placeholder="Search actions, targets, IPs"
            value={text}
            onInput={(e) => type((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => e.key === 'Escape' && text && (e.stopPropagation(), type(''))}
          />
          {text ? (
            <button type="button" aria-label="Clear search" onClick={() => type('')}>
              <CloseIcon size={12} />
            </button>
          ) : null}
        </label>
        <Segmented label="Type" value={f.type} options={TYPES} onChange={(v) => setQuery({ type: v })} />
        <MenuButton
          label={'Host: ' + (f.host || 'all hosts')}
          class="btn"
          items={[
            { label: 'All hosts', onSelect: () => setQuery({ host: null }) },
            ...(f.host && !hosts.includes(f.host) ? [f.host, ...hosts] : hosts).map((h) => ({ label: h, onSelect: () => setQuery({ host: h }) })),
          ]}
        >
          {f.host || 'All hosts'}
          <ChevronDown size={10} />
        </MenuButton>
        <MenuButton
          label={'Time: ' + range.label.toLowerCase()}
          class="btn"
          items={RANGES.map((r) => ({ label: r.label, onSelect: () => setQuery({ range: r.value === DEFAULT_RANGE ? null : r.value }) }))}
        >
          {range.label}
          <ChevronDown size={10} />
        </MenuButton>
      </div>
      <ErrorAlert>{err}</ErrorAlert>
      {late ? <Skeleton label="Loading the activity log…" /> : null}
      {page ? (
        <div class="alogwrap" aria-busy={loading}>
          <table class="alogtable">
            <thead>
              <tr>
                <th class="t">Time</th>
                <th class="w">Who</th>
                <th class="a">Action</th>
                <th>Target</th>
                <th class="h">Host</th>
                <th class="ip">IP</th>
              </tr>
            </thead>
            <tbody>
              {page.entries.map((e, i) => (
                <Row key={e.time + i} e={e} />
              ))}
            </tbody>
          </table>
          {page.entries.length === 0 ? (
            <div class="alogempty">
              {filtered ? 'No entries match these filters.' : 'Nothing has happened yet.'}
              {filtered ? (
                <button type="button" class="linkbtn" onClick={() => setQuery({ type: null, host: null, range: null, q: null })}>
                  Clear filters
                </button>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}
      {page ? (
        <div class="alogfoot">
          <span>
            Showing {int(page.entries.length)} of {int(page.total)} {page.total === 1 ? 'entry' : 'entries'}
          </span>
          {page.next ? (
            <Button small busy={more} onClick={showMore}>
              Show more
            </Button>
          ) : null}
          <span class="facts">{factsText(page.file)}</span>
        </div>
      ) : null}
    </section>
  );
}

function Row({ e }: { e: ActivityEntry }) {
  const tone = resultTone(e.result);
  const target = targetText(e);
  return (
    <tr>
      <td class="t" title={fullTime(e.time)}>
        {when(e.time)}
      </td>
      <td class="w">{whoText(e.who)}</td>
      <td class="a">
        <span class={'atag at-' + e.type}>{typeLabel(e.type)}</span>
        <span class={tone ? 'act ' + tone : 'act'}>{e.action}</span>
      </td>
      <td class="tg" title={target}>
        {target}
      </td>
      <td class="h">{e.host || '—'}</td>
      <td class="ip">{e.ip || '—'}</td>
    </tr>
  );
}
