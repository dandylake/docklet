import type { ButtonHTMLAttributes, ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';

type Variant = 'secondary' | 'primary' | 'danger' | 'row' | 'ghost' | 'link' | 'cancel';

export type ButtonProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'onClick' | 'type' | 'disabled' | 'children'> & {
  variant?: Variant;
  small?: boolean;
  icon?: boolean;
  busy?: boolean;
  disabled?: boolean;
  type?: 'button' | 'submit';
  /** A returned promise keeps the button busy until it settles. */
  onClick?: (e: MouseEvent) => unknown;
  children?: ComponentChildren;
};

export function Button({ variant = 'secondary', small, icon, busy, disabled, type = 'button', onClick, class: cls, children, ...rest }: ButtonProps) {
  const [running, setRunning] = useState(false);
  const isBusy = busy || running;
  const classes = ['btn', variant !== 'secondary' && variant, small && 'sm', icon && 'icon', cls].filter(Boolean).join(' ');
  return (
    <button
      {...rest}
      type={type}
      class={classes}
      disabled={disabled || isBusy}
      aria-busy={isBusy || undefined}
      onClick={(e) => {
        const r = onClick?.(e as MouseEvent);
        if (r && typeof (r as Promise<unknown>).finally === 'function') {
          setRunning(true);
          (r as Promise<unknown>).catch(() => {}).finally(() => setRunning(false));
        }
      }}
    >
      {isBusy && !icon ? <span class="spinner" aria-hidden="true" /> : null}
      {children}
    </button>
  );
}
