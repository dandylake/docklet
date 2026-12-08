// Settings rows on a phone (boards Mobile · Settings and More): rows inside a
// GroupList card, each with a label, an optional second line, and on the right a
// value, a chevron, a switch or an inline button. A code block row shows a command
// with its buttons under it.
import type { ComponentChildren } from 'preact';
import { ChevronRight } from './icons';

type Tone = 'green' | 'amber' | 'red' | 'blue' | 'muted';

export interface SRowProps {
  label: ComponentChildren;
  sub?: ComponentChildren;
  subTone?: Tone;
  /** Right of the label. */
  value?: ComponentChildren;
  valueTone?: Tone;
  /** The value in monospace. */
  mono?: boolean;
  monoSub?: boolean;
  /** A status dot before the label (a colour). */
  dot?: string;
  /** An icon tile before the label (More). */
  icon?: ComponentChildren;
  /** A small tag after the label. */
  tag?: ComponentChildren;
  /** Opens a page. */
  href?: string;
  /** Opens a sheet or runs something; the row is a button. */
  onClick?: () => void;
  /** Draw the chevron (rows with href or onClick that lead somewhere). */
  nav?: boolean;
  danger?: boolean;
  disabled?: boolean;
  /** A switch on the right; the row itself isn't a button then. */
  toggle?: { on: boolean; onChange: (on: boolean) => void; label: string; disabled?: boolean };
  /** An inline button on the right ("Sign out"). */
  action?: { label: string; onClick: () => void; danger?: boolean; busy?: boolean; disabled?: boolean; aria?: string };
  /** The download attribute, for a link that downloads. */
  download?: boolean;
  external?: boolean;
}

export function SRow(p: SRowProps) {
  const toneCls = (t?: Tone) => (t ? ' ' + t : '');
  const inner = (
    <>
      {p.dot ? <span class="srdot" style={`background: ${p.dot}`} /> : null}
      {p.icon ? <span class="sricon">{p.icon}</span> : null}
      <span class="srtext">
        <span class={'srlabel' + (p.danger ? ' red' : '')}>
          {p.label}
          {p.tag != null ? <span class="srtag">{p.tag}</span> : null}
        </span>
        {p.sub != null && p.sub !== '' ? <span class={'srsub' + toneCls(p.subTone) + (p.monoSub ? ' mono' : '')}>{p.sub}</span> : null}
      </span>
      {p.value != null && p.value !== '' ? <span class={'srvalue' + toneCls(p.valueTone) + (p.mono ? ' mono' : '')}>{p.value}</span> : null}
      {p.nav ? <ChevronRight size={14} class="srchev" /> : null}
    </>
  );
  if (p.toggle) {
    const t = p.toggle;
    return (
      <div class="msrow">
        {inner}
        <button type="button" role="switch" class="mswitch" aria-checked={t.on} aria-label={t.label} disabled={t.disabled} onClick={() => t.onChange(!t.on)}>
          <span />
        </button>
      </div>
    );
  }
  if (p.action) {
    const a = p.action;
    return (
      <div class="msrow">
        {inner}
        <button type="button" class={'sraction' + (a.danger ? ' red' : '')} aria-label={a.aria} disabled={a.disabled || a.busy} aria-busy={a.busy || undefined} onClick={a.onClick}>
          {a.busy ? <span class="spinner" aria-hidden="true" /> : null}
          {a.label}
        </button>
      </div>
    );
  }
  if (p.href && !p.disabled) {
    return (
      <a class="msrow" href={p.href} download={p.download || undefined} target={p.external ? '_blank' : undefined} rel={p.external ? 'noopener' : undefined}>
        {inner}
      </a>
    );
  }
  if (p.onClick) {
    return (
      <button type="button" class="msrow" disabled={p.disabled} onClick={p.onClick}>
        {inner}
      </button>
    );
  }
  return <div class="msrow">{inner}</div>;
}

/** A command to copy: the text in a code block, its buttons in a row under it. */
export function SCode(props: { sub?: ComponentChildren; code: string; label?: string; children?: ComponentChildren }) {
  return (
    <div class="srcode">
      {props.sub != null ? <span class="srsub">{props.sub}</span> : null}
      <pre aria-label={props.label}>{props.code}</pre>
      {props.children ? <span class="srbtns">{props.children}</span> : null}
    </div>
  );
}
