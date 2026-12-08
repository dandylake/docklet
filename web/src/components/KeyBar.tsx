// The row of extra keys above a phone's keyboard (boards Mobile · Editor and Run):
// indent, outdent and the characters YAML and shell commands need that a phone
// keyboard hides. A key never takes focus, so the keyboard stays up.
import type { ComponentChildren } from 'preact';

export interface Key {
  label: string;
  /** What the key shows when it has no icon. */
  text?: string;
  icon?: ComponentChildren;
  onPress: () => void;
  disabled?: boolean;
}

export function KeyBar(props: { keys: Key[]; label?: string; class?: string }) {
  return (
    <div class={'mkeys' + (props.class ? ' ' + props.class : '')} role="toolbar" aria-label={props.label ?? 'Extra keys'}>
      {props.keys.map((k) => (
        <button
          key={k.label}
          type="button"
          aria-label={k.label}
          title={k.label}
          disabled={k.disabled}
          // Keep focus (and the keyboard) in the text field.
          onPointerDown={(e) => e.preventDefault()}
          onMouseDown={(e) => e.preventDefault()}
          onClick={k.onPress}
        >
          {k.icon ?? k.text}
        </button>
      ))}
    </div>
  );
}

type Field = HTMLTextAreaElement | HTMLInputElement;

/** Lets the field's owner note the selection before a key-bar edit, as typing does. */
function before(el: Field) {
  el.dispatchEvent(new Event('beforeinput', { bubbles: true }));
}

/** Fires input so the field's owner sees the change, as typing would. */
function changed(el: Field) {
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

/** Types text at the cursor, replacing the selection. caret: where the cursor lands, from the text's start. */
export function typeText(el: Field | null, text: string, caret = text.length) {
  if (!el) return;
  const a = el.selectionStart ?? el.value.length;
  const b = el.selectionEnd ?? a;
  before(el);
  el.setRangeText(text, a, b, 'end');
  el.setSelectionRange(a + caret, a + caret);
  changed(el);
  el.focus();
}

/** The start of each line the selection touches. */
function lineStarts(v: string, a: number, b: number) {
  const starts: number[] = [];
  let i = v.lastIndexOf('\n', a - 1) + 1;
  starts.push(i);
  for (;;) {
    const n = v.indexOf('\n', i);
    if (n < 0 || n + 1 > b || (n + 1 === b && b > a)) break;
    i = n + 1;
    starts.push(i);
  }
  return starts;
}

/** Indents (dir 1) or outdents (dir -1) the lines the selection touches by unit. */
export function indentLines(el: HTMLTextAreaElement | null, dir: 1 | -1, unit = '  ') {
  if (!el) return;
  const v = el.value;
  const a = el.selectionStart;
  const b = el.selectionEnd;
  const starts = lineStarts(v, a, b);
  let out = v;
  let shiftA = 0;
  let shiftB = 0;
  for (let k = starts.length - 1; k >= 0; k--) {
    const s = starts[k];
    if (dir > 0) {
      out = out.slice(0, s) + unit + out.slice(s);
      shiftB += unit.length;
      if (k === 0) shiftA = unit.length;
    } else {
      let n = 0;
      while (n < unit.length && out[s + n] === ' ') n++;
      if (!n && out[s] === '\t') n = 1;
      if (!n) continue;
      out = out.slice(0, s) + out.slice(s + n);
      shiftB -= n;
      if (k === 0) shiftA = -Math.min(n, a - s);
    }
  }
  if (out === v) return;
  before(el);
  el.value = out;
  el.setSelectionRange(Math.max(starts[0], a + shiftA), Math.max(starts[0], b + shiftB));
  changed(el);
  el.focus();
}

/** Comments out the selected lines with prefix, or uncomments them when all already are. */
export function toggleComment(el: HTMLTextAreaElement | null, prefix = '# ') {
  if (!el) return;
  const v = el.value;
  const a = el.selectionStart;
  const b = el.selectionEnd;
  const starts = lineStarts(v, a, b);
  const bare = prefix.trimEnd();
  const lineAt = (s: number) => v.slice(s, v.indexOf('\n', s) < 0 ? v.length : v.indexOf('\n', s));
  const all = starts.every((s) => lineAt(s).trimStart().startsWith(bare));
  let out = v;
  let delta = 0;
  let first = 0;
  for (let k = starts.length - 1; k >= 0; k--) {
    const s = starts[k];
    const line = lineAt(s);
    const ind = line.length - line.trimStart().length;
    if (all) {
      const rest = line.slice(ind);
      const cut = rest.startsWith(prefix) ? prefix.length : bare.length;
      out = out.slice(0, s + ind) + out.slice(s + ind + cut);
      delta -= cut;
      if (k === 0) first = -cut;
    } else {
      out = out.slice(0, s + ind) + prefix + out.slice(s + ind);
      delta += prefix.length;
      if (k === 0) first = prefix.length;
    }
  }
  before(el);
  el.value = out;
  el.setSelectionRange(Math.max(starts[0], a + first), Math.max(starts[0], b + delta));
  changed(el);
  el.focus();
}
