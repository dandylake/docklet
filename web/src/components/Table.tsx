// The list table: pinned header, row hover, optional selection with select-all,
// optional collapsible groups, skeleton rows only after 300 ms, and empty or
// no-match states in place of rows.
import type { ComponentChildren } from 'preact';
import type { Signal } from '@preact/signals';
import { useDelayed } from '../lib/hooks';
import { ChevronDown, ChevronRight } from './icons';

export interface Column<T> {
  key: string;
  header: ComponentChildren;
  class?: string; // td and th class, e.g. "r" for right-aligned
  style?: string;
  cell: (row: T) => ComponentChildren;
}

export interface Group<T> {
  key: string;
  label: string;
  header: ComponentChildren; // the group row's middle cell
  actions?: ComponentChildren;
  rows: T[];
}

export interface TableProps<T> {
  label: string;
  columns: Column<T>[];
  /** undefined while loading. */
  rows: T[] | undefined;
  groups?: Group<T>[];
  rowKey: (r: T) => string;
  selection?: Signal<Set<string>>;
  selectLabel?: (r: T) => string;
  rowClass?: (r: T) => string | undefined;
  /** Extra attributes for a row's <tr>, such as draggable. */
  rowAttrs?: (r: T) => Record<string, unknown>;
  collapsed?: Signal<Set<string>>;
  minWidth?: number;
  /** Shown instead of rows when there are none (no data, or nothing matches). */
  empty?: ComponentChildren;
  loadingLabel?: string;
}

export function Table<T>(p: TableProps<T>) {
  const loading = p.rows === undefined;
  const late = useDelayed(loading);
  const rows = p.rows ?? [];
  const sel = p.selection;
  const keys = rows.map(p.rowKey);
  const picked = sel ? keys.filter((k) => sel.value.has(k)).length : 0;
  const all = sel && keys.length > 0 && picked === keys.length;
  const some = picked > 0 && !all;
  const ncols = p.columns.length + (sel ? 1 : 0);

  const toggleAll = () => {
    if (!sel) return;
    sel.value = all ? new Set() : new Set(keys);
  };
  const toggle = (k: string) => {
    if (!sel) return;
    const next = new Set(sel.value);
    if (next.has(k)) next.delete(k);
    else next.add(k);
    sel.value = next;
  };

  const renderRow = (r: T) => {
    const k = p.rowKey(r);
    const on = !!sel?.value.has(k);
    return (
      <tr {...(p.rowAttrs?.(r) ?? {})} key={k} data-key={k} class={['row', on && 'selected', p.rowClass?.(r)].filter(Boolean).join(' ')}>
        {sel ? (
          <td class="sel">
            <input type="checkbox" aria-label={p.selectLabel?.(r) ?? 'Select row'} checked={on} onChange={() => toggle(k)} />
          </td>
        ) : null}
        {p.columns.map((c) => (
          <td key={c.key} class={c.class} style={c.style}>
            {c.cell(r)}
          </td>
        ))}
      </tr>
    );
  };

  let body: ComponentChildren;
  if (loading) {
    body = null;
  } else if (!rows.length) {
    body = (
      <tr class="msg">
        <td colSpan={ncols}>{p.empty}</td>
      </tr>
    );
  } else if (p.groups) {
    body = p.groups.map((g) => {
      const open = !p.collapsed?.value.has(g.key);
      const flip = () => {
        if (!p.collapsed) return;
        const next = new Set(p.collapsed.value);
        if (open) next.add(g.key);
        else next.delete(g.key);
        p.collapsed.value = next;
      };
      const chev = (
        <button type="button" class="chev" onClick={flip} aria-expanded={open} aria-label={(open ? 'Collapse ' : 'Expand ') + g.label}>
          {open ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
        </button>
      );
      return [
        <tr key={'g:' + g.key} class="group">
          {sel ? (
            <>
              <td class="sel">{chev}</td>
              <td colSpan={ncols - 2}>{g.header}</td>
            </>
          ) : (
            // No checkbox column: the chevron sits before the header.
            <td colSpan={ncols - 1}>
              {chev}
              {g.header}
            </td>
          )}
          <td class="actions">{g.actions}</td>
        </tr>,
        ...(open ? g.rows.map(renderRow) : []),
      ];
    });
  } else {
    body = rows.map(renderRow);
  }

  return (
    <div class="tablewrap">
      <table class="table" aria-label={p.label} aria-busy={loading || undefined} style={p.minWidth ? `min-width: ${p.minWidth}px` : undefined}>
        <thead>
          <tr>
            {sel ? (
              <th class="sel">
                <input
                  type="checkbox"
                  aria-label="Select all"
                  checked={!!all}
                  disabled={loading || !keys.length}
                  ref={(el) => {
                    if (el) el.indeterminate = some;
                  }}
                  onChange={toggleAll}
                />
              </th>
            ) : null}
            {p.columns.map((c) => (
              <th key={c.key} class={headClass(c.class)} style={c.style}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{body}</tbody>
      </table>
      {loading && late ? <Skeleton label={p.loadingLabel ?? 'Loading…'} /> : null}
    </div>
  );
}

/** Header cells take only the column's alignment, not its cell styling (mono, colours). */
function headClass(cls?: string) {
  return cls?.split(' ').filter((x) => x === 'r' || x === 'actions' || x === 'nowrap').join(' ') || undefined;
}

const WIDTHS = [70, 55, 80, 45, 62, 50, 74, 58];

export function Skeleton({ label, rows = 5 }: { label: string; rows?: number }) {
  return (
    <div class="skel" aria-label={label} aria-busy="true" role="status">
      {WIDTHS.slice(0, rows).map((w, i) => (
        <div class="line" key={i}>
          <span class="box" />
          <span class="bar" style={`width: ${w * 2}px`} />
          <span style="flex: 1" />
          <span class="bar" style="width: 56px" />
        </div>
      ))}
      <span class="label">{label}</span>
    </div>
  );
}

/** "N selected" with actions and Clear selection. */
export function SelectionBar(props: { count: number; children: ComponentChildren; note?: ComponentChildren; onClear: () => void }) {
  if (!props.count) return null;
  return (
    <div class="selbar" role="region" aria-label="Selection">
      <span class="n">{props.count} selected</span>
      {props.children}
      {props.note ? <span class="note">{props.note}</span> : null}
      <button type="button" class="btn ghost sm clear" onClick={props.onClear}>
        Clear selection
      </button>
    </div>
  );
}
