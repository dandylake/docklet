// The Run page's template parts: the picker (Blank or a saved template) and the
// fields for a Compose file's values to fill in.
import { useEffect, useRef, useState } from 'preact/hooks';
import { generateSecret, type Template, type TemplateVar } from '../../lib/templates';

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;

/** Chooses what the Compose file starts from. "" is Blank. */
export function TemplatePicker(p: { list: Template[] | undefined; value: string; onPick: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const btn = useRef<HTMLButtonElement>(null);
  const cur = p.list?.find((t) => t.id === p.value);
  const label = cur ? cur.name + (cur.vars.length ? ` · ${plural(cur.vars.length, 'value')}` : '') : p.value ? p.value : 'Blank';

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setOpen(false);
        btn.current?.focus();
      }
    };
    document.addEventListener('mousedown', close);
    document.addEventListener('keydown', key, true);
    box.current?.querySelector<HTMLButtonElement>('[aria-selected=true]')?.focus();
    return () => {
      document.removeEventListener('mousedown', close);
      document.removeEventListener('keydown', key, true);
    };
  }, [open]);

  const pick = (id: string) => {
    setOpen(false);
    btn.current?.focus();
    if (id !== p.value) p.onPick(id);
  };
  // Up and down move between the options.
  const move = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const opts = [...box.current!.querySelectorAll<HTMLButtonElement>('[role=option]')];
    const i = opts.indexOf(document.activeElement as HTMLButtonElement);
    opts[(i + (e.key === 'ArrowDown' ? 1 : -1) + opts.length) % opts.length]?.focus();
  };

  const options: { id: string; name: string; desc: string; meta: string }[] = [
    { id: '', name: 'Blank', desc: 'Write or paste your own compose.yaml', meta: '' },
    ...(p.list ?? []).map((t) => ({ id: t.id, name: t.name, desc: t.description || t.services.join(', '), meta: t.vars.length ? plural(t.vars.length, 'value') : '' })),
  ];
  return (
    <div class="runfield tplpick" ref={box}>
      <span id="tpl-label">Template</span>
      <button ref={btn} type="button" class="tplbtn" aria-haspopup="listbox" aria-expanded={open} aria-labelledby="tpl-label tpl-value" onClick={() => setOpen(!open)}>
        <span id="tpl-value">{label}</span>
        <span aria-hidden="true">▾</span>
      </button>
      {open ? (
        <div class="tpllist" role="listbox" aria-label="Templates" onKeyDown={move}>
          {options.map((o) => (
            <button key={o.id} type="button" role="option" aria-selected={o.id === p.value} onClick={() => pick(o.id)}>
              <span class="mtext">
                <span>{o.name}</span>
                <span class="mmeta">{o.desc}</span>
              </span>
              <span class="mmeta">{o.meta}</span>
            </button>
          ))}
          {p.list === undefined ? <span class="tplnote">Loading templates…</span> : null}
          <a href="/run/templates" class="tplmanage" onClick={() => setOpen(false)}>
            Manage templates →
          </a>
        </div>
      ) : null}
    </div>
  );
}

/** A field for each value to fill in. An empty field means the default. */
export function TemplateValues(p: { vars: TemplateVar[]; values: Record<string, string>; onValue: (name: string, value: string) => void }) {
  return (
    <section class="tplvalues" aria-label="Template values">
      <div class="tplvhead">
        <b>Template values</b>
        <span>Filled in when you deploy · saved as plain values in compose.yaml</span>
      </div>
      <div class="tplvgrid">
        {p.vars.map((v) => {
          const value = p.values[v.name] ?? '';
          const field = (v: TemplateVar, value: string) => ({
            class: 'input mono',
            'aria-label': v.label,
            value,
            placeholder: v.hasDefault ? v.default || '(empty)' : 'Required',
            spellcheck: false,
            autocapitalize: 'off' as const,
            onInput: (e: Event) => p.onValue(v.name, (e.target as HTMLInputElement).value),
          });
          return (
            <label key={v.name} class="tplvar">
              <span class="tplvname">
                {v.label}
                <span class="mono">{v.name}</span>
                {v.secret ? <span class="tag amber">secret</span> : null}
              </span>
              <span class="tplvinput">
                {v.secret ? <input type="password" autocomplete="new-password" {...field(v, value)} /> : <input type="text" autocomplete="off" {...field(v, value)} />}
                {v.secret ? (
                  <button type="button" class="btn" onClick={() => p.onValue(v.name, generateSecret())}>
                    Generate
                  </button>
                ) : null}
              </span>
            </label>
          );
        })}
      </div>
    </section>
  );
}
