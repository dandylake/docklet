// Form fields: Field (label, hint, inline error), inputs, password with show/hide,
// checkbox with label, and the 6-box code input where a paste fills every box.
import type { ComponentChildren, PartialInputHTMLAttributes, Ref } from 'preact';
import { useId, useRef, useState } from 'preact/hooks';
import { EyeIcon, EyeOffIcon } from './icons';

export function Field(props: { label: ComponentChildren; hint?: ComponentChildren; error?: string | null; children: (id: string, describedBy?: string) => ComponentChildren; class?: string; style?: string }) {
  const id = useId();
  const hintId = props.hint ? id + '-hint' : undefined;
  const errId = props.error ? id + '-err' : undefined;
  const describedBy = [errId, hintId].filter(Boolean).join(' ') || undefined;
  return (
    <div class={'field ' + (props.class ?? '')} style={props.style}>
      <label class="label" for={id}>
        {props.label}
      </label>
      {props.children(id, describedBy)}
      {props.error ? (
        <span id={errId} class="error" role="alert">
          {props.error}
        </span>
      ) : null}
      {props.hint ? (
        <span id={hintId} class="hint">
          {props.hint}
        </span>
      ) : null}
    </div>
  );
}

type InputProps = Omit<PartialInputHTMLAttributes<HTMLInputElement>, 'onInput' | 'value' | 'role'> & {
  value: string;
  onValue: (v: string) => void;
  mono?: boolean;
  lg?: boolean;
  invalid?: boolean;
  inputRef?: Ref<HTMLInputElement>;
};

export function TextInput({ value, onValue, mono, lg, invalid, inputRef, class: cls, ...rest }: InputProps) {
  return (
    <input
      {...(rest as Record<string, unknown>)}
      ref={inputRef}
      class={['input', mono && 'mono', lg && 'lg', cls].filter(Boolean).join(' ')}
      value={value}
      aria-invalid={invalid ? 'true' : undefined}
      onInput={(e) => onValue((e.target as HTMLInputElement).value)}
    />
  );
}

export function PasswordInput(props: InputProps) {
  const [show, setShow] = useState(false);
  return (
    <div class="pw">
      <TextInput {...props} type={show ? 'text' : 'password'} spellcheck={false} autocapitalize="off" />
      <button type="button" onClick={() => setShow(!show)} aria-label={show ? 'Hide password' : 'Show password'} aria-pressed={show}>
        {show ? <EyeOffIcon /> : <EyeIcon />}
      </button>
    </div>
  );
}

export function Select<T extends string>(props: { id?: string; value: T; onValue: (v: T) => void; options: { value: T; label: string }[]; disabled?: boolean; 'aria-label'?: string; 'aria-describedby'?: string }) {
  return (
    <select
      id={props.id}
      class="select"
      value={props.value}
      disabled={props.disabled}
      aria-label={props['aria-label']}
      aria-describedby={props['aria-describedby']}
      onChange={(e) => props.onValue((e.target as HTMLSelectElement).value as T)}
    >
      {props.options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

export function Checkbox(props: { checked: boolean; onChange: (v: boolean) => void; children?: ComponentChildren; small?: boolean; disabled?: boolean; 'aria-label'?: string; indeterminate?: boolean; class?: string }) {
  const box = (
    <input
      type="checkbox"
      checked={props.checked}
      disabled={props.disabled}
      aria-label={props['aria-label']}
      ref={(el) => {
        if (el) el.indeterminate = !!props.indeterminate;
      }}
      onChange={(e) => props.onChange((e.target as HTMLInputElement).checked)}
    />
  );
  if (props.children == null) return box;
  return (
    <label class={['check', props.small && 'sm', props.class].filter(Boolean).join(' ')}>
      {box}
      {props.children}
    </label>
  );
}

/** Six boxes for a TOTP code. Typing moves on, Backspace moves back, paste fills all. */
export function CodeInput(props: { value: string; onValue: (v: string) => void; onComplete?: (v: string) => void; invalid?: boolean; autoFocus?: boolean; length?: number }) {
  const n = props.length ?? 6;
  const refs = useRef<(HTMLInputElement | null)[]>([]);
  const digits = props.value.padEnd(n, ' ').slice(0, n).split('');
  const set = (v: string) => {
    const clean = v.replace(/\D/g, '').slice(0, n);
    props.onValue(clean);
    if (clean.length === n) props.onComplete?.(clean);
    return clean;
  };
  return (
    <div class="codes" role="group" aria-label="Six-digit code" aria-invalid={props.invalid ? 'true' : undefined}>
      {digits.map((d, i) => (
        <input
          key={i}
          ref={(el) => {
            refs.current[i] = el;
          }}
          value={d.trim()}
          inputMode="numeric"
          autocomplete={i === 0 ? 'one-time-code' : 'off'}
          aria-label={`Digit ${i + 1}`}
          autoFocus={props.autoFocus && i === 0}
          maxLength={i === 0 ? n : 1}
          onFocus={(e) => (e.target as HTMLInputElement).select()}
          onInput={(e) => {
            const el = e.target as HTMLInputElement;
            const typed = el.value.replace(/\D/g, '');
            if (typed.length > 1) {
              // Autofill or paste into one box.
              const v = set(typed);
              refs.current[Math.min(v.length, n - 1)]?.focus();
              return;
            }
            const cur = props.value.padEnd(i, ' ').split('');
            cur[i] = typed;
            const v = set(cur.join('').replace(/ /g, ''));
            el.value = typed;
            if (typed && i < n - 1) refs.current[Math.min(v.length, i + 1)]?.focus();
          }}
          onKeyDown={(e) => {
            if (e.key === 'Backspace' && !(e.target as HTMLInputElement).value && i > 0) {
              e.preventDefault();
              set(props.value.slice(0, i - 1));
              refs.current[i - 1]?.focus();
            } else if (e.key === 'ArrowLeft' && i > 0) refs.current[i - 1]?.focus();
            else if (e.key === 'ArrowRight' && i < n - 1) refs.current[i + 1]?.focus();
          }}
          onPaste={(e) => {
            e.preventDefault();
            const v = set(e.clipboardData?.getData('text') ?? '');
            refs.current[Math.min(v.length, n - 1)]?.focus();
          }}
        />
      ))}
    </div>
  );
}

export function ErrorAlert({ children }: { children: ComponentChildren }) {
  if (!children) return null;
  return (
    <div role="alert" class="alert err">
      <span class="glyph">!</span>
      <span>{children}</span>
    </div>
  );
}
