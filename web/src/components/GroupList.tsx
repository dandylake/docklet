// A rounded group card with an uppercase heading, a note on the right and rows
// inside (Mobile boards: Containers' projects, More, Settings, the resource lists).
// With collapse, the heading is a button that folds the card away.
import type { ComponentChildren } from 'preact';
import { ChevronDown, ChevronRight } from './icons';

export interface GroupListProps {
  title?: ComponentChildren;
  /** Muted text after the title: "· 3 of 3 running". */
  summary?: ComponentChildren;
  /** Right of the heading. */
  note?: ComponentChildren;
  noteTone?: 'amber' | 'green' | 'red' | 'blue';
  /** Under the card. */
  foot?: ComponentChildren;
  collapse?: { open: boolean; onToggle: () => void };
  label?: string;
  class?: string;
  children?: ComponentChildren;
}

export function GroupList(p: GroupListProps) {
  const open = p.collapse ? p.collapse.open : true;
  const noteEl = p.note != null && p.note !== '' ? <span class={'mgnote' + (p.noteTone ? ' ' + p.noteTone : '')}>{p.note}</span> : null;
  const heading =
    p.title == null ? null : p.collapse ? (
      <button type="button" class="mghead" aria-expanded={open} onClick={p.collapse.onToggle}>
        {open ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
        <span class="mgtitle">{p.title}</span>
        {p.summary != null ? <span class="mgsum">{p.summary}</span> : null}
        {noteEl}
      </button>
    ) : (
      <div class="mghead">
        <h2 class="mgtitle">{p.title}</h2>
        {p.summary != null ? <span class="mgsum">{p.summary}</span> : null}
        {noteEl}
      </div>
    );
  return (
    <section class={'mgroup' + (p.class ? ' ' + p.class : '')} aria-label={p.label ?? (typeof p.title === 'string' ? p.title : undefined)}>
      {heading}
      {open ? <div class="mgcard">{p.children}</div> : null}
      {open && p.foot ? <p class="mgfoot">{p.foot}</p> : null}
    </section>
  );
}
