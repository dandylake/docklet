import type { ComponentChildren } from 'preact';

export interface SegOption<T extends string> {
  value: T;
  label: ComponentChildren;
  count?: number;
  countClass?: string;
}

export function Segmented<T extends string>(props: { label: string; value: T; options: SegOption<T>[]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={props.label} class="seg">
      {props.options.map((o) => (
        <button type="button" key={o.value} aria-pressed={o.value === props.value} onClick={() => props.onChange(o.value)}>
          {o.label}
          {o.count != null ? ' ' : null}
          {o.count != null ? <span class={'count ' + (o.countClass ?? '')}>{o.count}</span> : null}
        </button>
      ))}
    </div>
  );
}
