// Radio choices as bordered cards with a title and a detail line, as Extract's
// "Into a new folder / Into this folder" on the Files board. Arrow keys move
// between them, as in any radio group.
import type { ComponentChildren } from 'preact';

export interface RadioCard<T extends string> {
  value: T;
  label: ComponentChildren;
  detail?: ComponentChildren;
}

export function RadioCards<T extends string>(props: { label: string; value: T; options: RadioCard<T>[]; onChange: (v: T) => void }) {
  const i = props.options.findIndex((o) => o.value === props.value);
  const onKey = (e: KeyboardEvent) => {
    const step = e.key === 'ArrowDown' || e.key === 'ArrowRight' ? 1 : e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const n = props.options.length;
    const next = props.options[(i + step + n) % n];
    props.onChange(next.value);
    const group = (e.currentTarget as HTMLElement).closest('[role=radiogroup]');
    requestAnimationFrame(() => group?.querySelector<HTMLElement>('[aria-checked=true]')?.focus());
  };
  return (
    <div role="radiogroup" aria-label={props.label} class="rcards">
      {props.options.map((o) => {
        const on = o.value === props.value;
        return (
          <button type="button" role="radio" key={o.value} aria-checked={on} tabIndex={on ? 0 : -1} class="rcard" onClick={() => props.onChange(o.value)} onKeyDown={onKey}>
            <span class="rdot" aria-hidden="true" />
            <span class="rtext">
              <span>{o.label}</span>
              {o.detail ? <span class="rdetail">{o.detail}</span> : null}
            </span>
          </button>
        );
      })}
    </div>
  );
}
