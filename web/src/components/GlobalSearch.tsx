// The search box (Global search): "/" focuses it, and from two characters typing
// opens the search page (/search), which then follows the box as you type. On the
// page the arrows move through its results and Enter opens one.
import { useEffect, useRef, useState } from 'preact/hooks';
import { navigate, path, setQuery } from '../lib/router';
import { appSearch, openRow, searchHref } from '../lib/search';
import { CloseIcon, SearchIcon } from './icons';

/** Typing in a field: "/" is text there, not a shortcut. */
const typing = (t: EventTarget | null) => t instanceof HTMLElement && (t.isContentEditable || !!t.closest('input, textarea, select, [contenteditable]'));

const MIN_CHARS = 2;

/**
 * phone: the search page's own box on a phone, 16 px so iOS doesn't zoom, and
 * focused when the page opens with nothing in it.
 */
export function GlobalSearch(props: { phone?: boolean } = {}) {
  const s = appSearch();
  const box = useRef<HTMLInputElement>(null);
  const onPage = path.value === '/search';
  // Away from the page the box keeps its own text until it's long enough to search.
  const [draft, setDraft] = useState('');
  const value = onPage ? s.params.value.q : draft;

  useEffect(() => {
    if (!onPage) setDraft('');
  }, [onPage]);

  useEffect(() => {
    if (props.phone && !value) box.current?.focus();
  }, []);

  useEffect(() => {
    if (props.phone) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
      e.preventDefault();
      box.current?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  const write = (v: string) => {
    if (onPage) setQuery({ q: v || null });
    else if (v.trim().length >= MIN_CHARS) navigate(searchHref({ q: v }));
    else setDraft(v);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const flat = s.view.value.flat;
    if (onPage && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault();
      s.move(e.key === 'ArrowDown' ? 1 : -1);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const row = flat[Math.min(s.active.value, flat.length - 1)];
      if (onPage && row) openRow(row, value);
      else if (!onPage && value.trim()) navigate(searchHref({ q: value }));
    } else if (e.key === 'Escape') {
      e.preventDefault();
      if (value) write('');
      else box.current?.blur();
    }
  };

  return (
    <div class="gsearch">
      <label class={onPage ? 'search on' : 'search'}>
        <SearchIcon size={props.phone ? 16 : 14} />
        <input
          ref={box}
          type="search"
          aria-label="Search everything"
          aria-controls={onPage ? 'sr-results' : undefined}
          enterkeyhint="search"
          autocapitalize="off"
          autocorrect="off"
          spellcheck={false}
          placeholder="Search containers, images, volumes, files"
          value={value}
          onInput={(e) => write(e.currentTarget.value)}
          onKeyDown={onKeyDown}
          onFocus={() => s.load()}
        />
        {value ? (
          <button
            type="button"
            class="sclear"
            aria-label="Clear search"
            onClick={() => {
              write('');
              box.current?.focus();
            }}
          >
            <CloseIcon size={props.phone ? 11 : 10} />
          </button>
        ) : props.phone ? null : (
          <span class="kbd">/</span>
        )}
      </label>
    </div>
  );
}
