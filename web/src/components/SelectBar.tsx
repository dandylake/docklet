// Select mode on a phone (boards Mobile · Containers selecting and Files
// selecting): the page header becomes Select all · n selected · Done, and an action
// bar takes the tab bar's place at the bottom of the screen.
import type { ComponentChildren } from 'preact';
import { signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';

/** True while a page is in select mode: the shell hides the tab bar. */
export const selectMode = signal(false);

export function SelectHeader(props: { count: number; total: number; sub?: ComponentChildren; onAll: (all: boolean) => void; onDone: () => void; noun?: string }) {
  const all = props.total > 0 && props.count >= props.total;
  return (
    <div class="mselhead">
      <button type="button" class="mtextbtn" disabled={!props.total} onClick={() => props.onAll(!all)}>
        {all ? 'Select none' : 'Select all'}
      </button>
      <span class="mselcount" role="status">
        <b>{props.count ? `${props.count} selected` : `Select ${props.noun ?? 'items'}`}</b>
        {props.count && props.sub != null ? <span>{props.sub}</span> : null}
      </span>
      <button type="button" class="mhbtn" onClick={props.onDone}>
        Done
      </button>
    </div>
  );
}

export interface BarAction {
  label: string;
  icon?: ComponentChildren;
  onClick: () => void;
  danger?: boolean;
  disabled?: boolean;
}

/**
 * The bottom bar in select mode. With icons it's a row of icon-over-label buttons
 * (Files); without, a line of text and big buttons (Containers).
 */
export function ActionBar(props: { label: string; note?: ComponentChildren; actions: BarAction[] }) {
  useEffect(() => {
    selectMode.value = true;
    return () => {
      selectMode.value = false;
    };
  }, []);
  const icons = props.actions.some((a) => a.icon);
  return (
    <div class={'mactbar' + (icons ? ' icons' : '')} role="toolbar" aria-label={props.label}>
      {props.note != null ? <span class="mabnote">{props.note}</span> : null}
      <div class="mabrow" style={`grid-template-columns: repeat(${props.actions.length}, minmax(0, 1fr))`}>
        {props.actions.map((a) => (
          <button key={a.label} type="button" class={a.danger ? 'danger' : undefined} disabled={a.disabled} onClick={a.onClick}>
            {a.icon}
            <span>{a.label}</span>
          </button>
        ))}
      </div>
    </div>
  );
}

/** The round tick at the start of a row in select mode. */
export function SelectTick(props: { on: boolean; label: string; onChange: (on: boolean) => void }) {
  return (
    <button type="button" role="checkbox" class="mtick" aria-checked={props.on} aria-label={props.label} onClick={() => props.onChange(!props.on)}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="#FFFFFF" stroke-width="3" aria-hidden="true">
        <path d="m5 12 5 5 9-10" />
      </svg>
    </button>
  );
}
