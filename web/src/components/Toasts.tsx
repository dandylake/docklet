// Notifications, bottom right, newest on top. Success and info close after 5 s;
// errors and warnings stay. At most 4 show; older ones collapse into "N more".
// The stack never grows past the top of the window: past that it scrolls, with the
// newest still in view. A panel in the same corner lifts it with toastsLift.
import type { ComponentChildren } from 'preact';
import { signal } from '@preact/signals';

export type ToastKind = 'ok' | 'info' | 'warn' | 'err';
export interface ToastInput {
  kind: ToastKind;
  title: string;
  body?: ComponentChildren;
  action?: { label: string; run: () => void };
  /** 0–1: shows a progress bar and keeps the toast open. */
  progress?: number;
  glyph?: string;
  /** Called when the person closes it with ×. */
  onDismiss?: () => void;
}
interface Toast extends ToastInput {
  id: number;
}

const GLYPH: Record<ToastKind, string> = { ok: '✓', err: '!', warn: '!', info: 'i' };
const MAX = 4;
const LIFE = 5000;

export const toasts = signal<Toast[]>([]);
/**
 * How far above the window's bottom edge the stack starts, in px, while a panel
 * (the Files upload panel) holds that corner; 0 for the usual place.
 */
export const toastsLift = signal(0);
const expanded = signal(false);
const timers = new Map<number, ReturnType<typeof setTimeout>>();
let seq = 0;

function arm(t: Toast) {
  clearTimeout(timers.get(t.id));
  if ((t.kind === 'ok' || t.kind === 'info') && t.progress === undefined) {
    timers.set(
      t.id,
      setTimeout(() => dismiss(t.id), LIFE),
    );
  }
}

export function toast(input: ToastInput) {
  const t = { ...input, id: ++seq };
  toasts.value = [t, ...toasts.value];
  arm(t);
  return {
    id: t.id,
    update: (patch: Partial<ToastInput>) => update(t.id, patch),
    dismiss: () => dismiss(t.id),
  };
}

export function update(id: number, patch: Partial<ToastInput>) {
  let found: Toast | undefined;
  toasts.value = toasts.value.map((t) => (t.id === id ? (found = { ...t, ...patch }) : t));
  if (found) arm(found);
}

export function dismiss(id: number) {
  clearTimeout(timers.get(id));
  timers.delete(id);
  toasts.value = toasts.value.filter((t) => t.id !== id);
  if (toasts.value.length <= MAX) expanded.value = false;
}

/** Shorthands. */
export const notify = {
  ok: (title: string, body?: ComponentChildren) => toast({ kind: 'ok', title, body }),
  info: (title: string, body?: ComponentChildren) => toast({ kind: 'info', title, body }),
  warn: (title: string, body?: ComponentChildren, action?: ToastInput['action']) => toast({ kind: 'warn', title, body, action }),
  err: (title: string, body?: ComponentChildren, action?: ToastInput['action']) => toast({ kind: 'err', title, body, action }),
};

export function Toasts() {
  const list = toasts.value;
  const lift = toastsLift.value;
  if (!list.length) return null;
  const shown = expanded.value ? list : list.slice(0, MAX);
  const more = list.length - shown.length;
  return (
    <div class="toasts" aria-live="polite" style={lift ? `--toasts-bottom: ${lift}px` : undefined}>
      {shown.map((t) => (
        <div key={t.id} class={'toast ' + (t.kind === 'err' ? 'err' : '')} role={t.kind === 'err' || t.kind === 'warn' ? 'alert' : 'status'}>
          <span class={'glyph ' + t.kind} aria-hidden="true">
            {t.glyph ?? GLYPH[t.kind]}
          </span>
          <span class="text">
            <b>{t.title}</b>
            {t.body ? <span>{t.body}</span> : null}
            {t.progress !== undefined ? (
              <span class="progress" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(t.progress * 100)}>
                <span style={`width: ${Math.round(t.progress * 100)}%`} />
              </span>
            ) : null}
          </span>
          <span class="controls">
            <button
              type="button"
              class="dismiss"
              aria-label="Dismiss"
              onClick={() => {
                dismiss(t.id);
                t.onDismiss?.();
              }}
            >
              ×
            </button>
            {t.action ? (
              <button
                type="button"
                class="act"
                onClick={() => {
                  t.action!.run();
                  dismiss(t.id);
                }}
              >
                {t.action.label}
              </button>
            ) : null}
          </span>
        </div>
      ))}
      {more > 0 ? (
        <button type="button" class="more" onClick={() => (expanded.value = true)}>
          {more} more
        </button>
      ) : null}
    </div>
  );
}
