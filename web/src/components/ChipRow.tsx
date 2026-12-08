// Filter chips under a phone page's title: one row that scrolls sideways with no
// visible scrollbar, each chip with an optional count.
export interface Chip<T extends string> {
  value: T;
  label: string;
  count?: number;
  /** The count's colour: amber when something needs attention. */
  tone?: 'amber' | 'red';
}

export function ChipRow<T extends string>(props: { label: string; value: T; options: Chip<T>[]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={props.label} class="mchips">
      {props.options.map((o) => (
        <button key={o.value} type="button" class="mchip" aria-pressed={o.value === props.value} onClick={() => props.onChange(o.value)}>
          {o.label}
          {o.count !== undefined ? <span class={'n' + (o.tone && o.count ? ' ' + o.tone : '')}>{o.count}</span> : null}
        </button>
      ))}
    </div>
  );
}
