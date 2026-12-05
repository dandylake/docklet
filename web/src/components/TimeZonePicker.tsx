// A searchable time zone list: type to filter, arrows to move, Enter to pick.
// The first choice is '' ("Browser's time zone (Europe/Warsaw)").
import { useEffect, useId, useMemo, useRef, useState } from 'preact/hooks';
import { browserZone } from '../lib/settings';

/** "UTC−05:00" for a zone at this moment. */
export function zoneOffset(tz: string, at = new Date()): string {
  try {
    const part = new Intl.DateTimeFormat('en-US', { timeZone: tz, timeZoneName: 'longOffset' }).formatToParts(at).find((p) => p.type === 'timeZoneName')?.value ?? 'GMT';
    const off = part.replace(/^GMT/, '') || '+00:00';
    return 'UTC' + off.replace('-', '−');
  } catch {
    return '';
  }
}

let all: { value: string; label: string }[] | null = null;
function zones() {
  if (all) return all;
  let names: string[] = [];
  try {
    names = Intl.supportedValuesOf('timeZone');
  } catch {
    names = [];
  }
  if (!names.includes('UTC')) names = ['UTC', ...names];
  all = names.map((z) => ({ value: z, label: `${z} (${zoneOffset(z)})` }));
  return all;
}

export function zoneLabel(tz: string) {
  return tz ? `${tz} (${zoneOffset(tz)})` : `Browser's time zone (${browserZone()})`;
}

export function TimeZonePicker(props: { id?: string; value: string; onValue: (tz: string) => void; invalid?: boolean; describedBy?: string }) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState('');
  const [active, setActive] = useState(0);
  const listId = useId();
  const box = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLUListElement>(null);

  const options = useMemo(() => {
    const opts = [{ value: '', label: zoneLabel('') }, ...zones()];
    const q = text.trim().toLowerCase().replace(/\s+/g, '_');
    if (!open || !q) return opts;
    return opts.filter((o) => o.label.toLowerCase().replace(/\s+/g, '_').includes(q) || o.value.toLowerCase().includes(q));
  }, [text, open]);

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener('mousedown', away);
    return () => document.removeEventListener('mousedown', away);
  }, [open]);

  useEffect(() => {
    list.current?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [active, open]);

  const show = () => {
    setText('');
    setOpen(true);
    setActive(Math.max(0, [{ value: '' }, ...zones()].findIndex((o) => o.value === props.value)));
  };
  const pick = (v: string) => {
    props.onValue(v);
    setOpen(false);
  };
  const onKey = (e: KeyboardEvent) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'Enter')) {
      e.preventDefault();
      show();
      return;
    }
    if (!open) return;
    if (e.key === 'ArrowDown') setActive((i) => Math.min(options.length - 1, i + 1));
    else if (e.key === 'ArrowUp') setActive((i) => Math.max(0, i - 1));
    else if (e.key === 'Enter' && options[active]) pick(options[active].value);
    else if (e.key === 'Escape') {
      e.stopPropagation();
      setOpen(false);
    } else return;
    e.preventDefault();
  };

  return (
    <div class="tzpick" ref={box}>
      <input
        id={props.id}
        class="input"
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open && options[active] ? `${listId}-${active}` : undefined}
        aria-invalid={props.invalid ? 'true' : undefined}
        aria-describedby={props.describedBy}
        autocomplete="off"
        spellcheck={false}
        value={open ? text : zoneLabel(props.value)}
        placeholder={open ? 'Search time zones' : undefined}
        onFocus={show}
        onClick={() => !open && show()}
        onInput={(e) => {
          setText((e.target as HTMLInputElement).value);
          setActive(0);
          setOpen(true);
        }}
        onKeyDown={onKey}
        onBlur={(e) => !box.current?.contains(e.relatedTarget as Node) && setOpen(false)}
      />
      {open ? (
        <ul id={listId} role="listbox" ref={list} aria-label="Time zones">
          {options.length ? (
            options.map((o, i) => (
              <li
                key={o.value || 'browser'}
                id={`${listId}-${i}`}
                data-i={i}
                role="option"
                aria-selected={o.value === props.value}
                class={i === active ? 'active' : undefined}
                onMouseDown={(e) => (e.preventDefault(), pick(o.value))}
                onMouseMove={() => setActive(i)}
              >
                {o.label}
              </li>
            ))
          ) : (
            <li class="none">No time zone matches “{text}”</li>
          )}
        </ul>
      ) : null}
    </div>
  );
}
