// The header's search box (Global search): "/" focuses it; results drop down
// grouped by kind, with the arrow keys, Enter and Esc.
import { useEffect, useRef, useState } from 'preact/hooks';
import { hostLabel, manyHosts } from '../lib/hosts';
import { type Group, type Hit, type HostSearchState, pick, shownHits, useGlobalSearch } from '../lib/search';
import { SearchIcon } from './icons';

/** Typing in a field: "/" is text there, not a shortcut. */
const typing = (t: EventTarget | null) => t instanceof HTMLElement && (t.isContentEditable || !!t.closest('input, textarea, select, [contenteditable]'));

const NOTE: Partial<Record<HostSearchState, (name: string) => string>> = {
  stopped: (n) => `Stopped early on ${n}, refine the search`,
  offline: (n) => `${n} is offline, not searched`,
  unsupported: (n) => `${n} can't search files: update its agent`,
  error: (n) => `Couldn't search files on ${n}`,
};

/** autoFocus: the phone's search, opened from its button. onLeave: Esc in an empty box, there. */
export function GlobalSearch(props: { autoFocus?: boolean; onLeave?: () => void } = {}) {
  const s = useGlobalSearch();
  const box = useRef<HTMLInputElement>(null);
  const [focused, setFocused] = useState(false);

  useEffect(() => {
    if (props.autoFocus) box.current?.focus();
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
      e.preventDefault();
      box.current?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  const r = s.results.value;
  const shown = shownHits(r);
  const active = Math.min(s.active.value, shown.length - 1);
  const open = focused && !r.tooShort;

  const choose = (h: Hit) => {
    s.query.value = '';
    box.current?.blur();
    pick(h);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      s.active.value = Math.max(0, Math.min(shown.length - 1, active + (e.key === 'ArrowDown' ? 1 : -1)));
    } else if (e.key === 'Enter' && shown[active]) {
      e.preventDefault();
      choose(shown[active]);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      if (s.query.value) s.query.value = '';
      else if (props.onLeave) props.onLeave();
      else box.current?.blur();
    }
  };

  const searching = Object.values(r.hosts).includes('searching');
  const notes = Object.entries(r.hosts).flatMap(([id, st]) => (NOTE[st] ? [NOTE[st]!(hostLabel(id))] : []));
  let index = 0;
  const section = (title: string, g: Group, extra?: preact.ComponentChildren) =>
    g.hits.length || extra ? (
      <div class="gs-group" role="group" aria-label={title}>
        <div class="gs-head">
          {title}
          {extra}
        </div>
        {g.hits.map((h) => {
          const i = index++;
          return (
            <div key={i} role="option" id={`gs-${i}`} aria-selected={i === active} class="gs-hit" onMouseEnter={() => (s.active.value = i)} onClick={() => choose(h)}>
              <span class="gs-label">{h.label}</span>
              <span class="gs-detail">{h.detail}</span>
              {manyHosts() ? <span class="gs-host">{hostLabel(h.host)}</span> : null}
            </div>
          );
        })}
        {g.more ? <div class="gs-more">{g.more} more, refine the search</div> : null}
      </div>
    ) : null;

  return (
    <div class="gsearch">
      <label class="search">
        <SearchIcon />
        <input
          ref={box}
          role="combobox"
          aria-label="Search everything"
          aria-expanded={open}
          aria-controls="gs-list"
          aria-activedescendant={open && shown.length ? `gs-${active}` : undefined}
          aria-autocomplete="list"
          placeholder="Search containers, images, volumes, files"
          value={s.query.value}
          onInput={(e) => (s.query.value = e.currentTarget.value)}
          onKeyDown={onKeyDown}
          onFocus={() => {
            setFocused(true);
            s.focus();
          }}
          onBlur={() => {
            setFocused(false);
            s.blur();
          }}
        />
        <span class="kbd">/</span>
      </label>
      {open ? (
        // mousedown would take focus from the box and close the list before the click lands
        <div id="gs-list" role="listbox" aria-label="Search results" class="gs-list" onMouseDown={(e) => e.preventDefault()}>
          {section('Containers', r.containers)}
          {section('Images', r.images)}
          {section('Volumes', r.volumes)}
          {section('Files', r.files, searching ? <span class="gs-busy">searching…</span> : null)}
          {!shown.length && !searching ? <div class="gs-empty">Nothing matches “{r.q}”</div> : null}
          {notes.length ? (
            <div class="gs-notes">
              {notes.map((n) => (
                <div key={n}>{n}</div>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
