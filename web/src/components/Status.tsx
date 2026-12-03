// Status always pairs colour with a word.
import type { ComponentChildren } from 'preact';

export type Tone = 'green' | 'amber' | 'red' | 'blue' | 'gray';
const COLOR: Record<Tone, string> = { green: 'var(--green)', amber: 'var(--amber)', red: 'var(--red)', blue: 'var(--blue)', gray: 'var(--muted)' };

/** Dot plus word. `strong` colours the word too (anything but plain running). */
export function StatusDot(props: { tone: Tone; children: ComponentChildren; strong?: boolean }) {
  return (
    <span class="status">
      <span class="dot" style={`background: ${COLOR[props.tone]}`} />
      <span style={props.strong ? `color: ${COLOR[props.tone]}; font-weight: 500` : 'color: var(--text-2)'}>{props.children}</span>
    </span>
  );
}

export function Pill(props: { tone: Tone; children: ComponentChildren; title?: string }) {
  return (
    <span class={'pill ' + props.tone} title={props.title}>
      {props.children}
    </span>
  );
}

/** A container name chip (Used by, Connected containers), dimmed when stopped. */
export function Chip(props: { name: string; running: boolean; href?: string }) {
  const inner = (
    <>
      <span class="dot" style={`background: ${props.running ? 'var(--green)' : '#4A4F59'}`} />
      {props.name}
    </>
  );
  return props.href ? (
    <a class={'chip' + (props.running ? '' : ' off')} href={props.href} title={props.running ? undefined : 'Stopped'}>
      {inner}
    </a>
  ) : (
    <span class={'chip' + (props.running ? '' : ' off')}>{inner}</span>
  );
}
