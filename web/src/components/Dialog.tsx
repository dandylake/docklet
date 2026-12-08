// Dialogs: a modal with title, optional status pill, body and footer. Esc and the
// backdrop close it (not while it's busy), focus is trapped inside and returns to
// where it was. ConfirmDialog is the red-confirm layout for destructive actions.
import type { ComponentChildren, VNode } from 'preact';
import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { CloseIcon } from './icons';
import { Button } from './Button';
import { ErrorAlert } from './form';
import { narrow } from '../lib/viewport';

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export interface DialogProps {
  title: ComponentChildren;
  /** Right of the title: a pill, a path, "on homelab-01". */
  meta?: ComponentChildren;
  onClose: () => void;
  footer?: ComponentChildren;
  children?: ComponentChildren;
  size?: 'sm' | 'md' | 'lg' | 'xl';
  /** Extra classes for the dialog and for its body. */
  class?: string;
  bodyClass?: string;
  busy?: boolean;
  closeButton?: boolean;
  label?: string;
  /** Selector of the element to focus first; defaults to the first field, else the last footer button. */
  initialFocus?: string;
  onSubmit?: () => void;
}

export function Dialog(p: DialogProps) {
  const ref = useRef<HTMLDivElement>(null);
  useModal(ref, p.onClose, p.busy, (el) =>
    (p.initialFocus && el.querySelector<HTMLElement>(p.initialFocus)) ||
    el.querySelector<HTMLElement>('.body input:not([type=checkbox]):not([disabled]), .body textarea, .body select') ||
    [...el.querySelectorAll<HTMLElement>('footer button:not([disabled])')].pop() ||
    el,
  );

  const content = (
    <>
      <header>
        <h2 id="dlg-title">{p.title}</h2>
        {p.meta}
        {p.closeButton ? (
          <button type="button" class="x" aria-label="Close" onClick={() => !p.busy && p.onClose()}>
            <CloseIcon />
          </button>
        ) : null}
      </header>
      {p.children != null ? <div class={p.bodyClass ? 'body ' + p.bodyClass : 'body'}>{p.children}</div> : null}
      {p.footer ? <footer>{p.footer}</footer> : null}
    </>
  );

  // On a phone the same dialog rises from the bottom as a sheet: the words, fields
  // and buttons stay; the buttons stack full width with the confirm on top.
  if (narrow.value) {
    return (
      <div class="sheetwrap">
        <button type="button" class="sheetback" aria-label="Close" tabIndex={-1} onClick={() => !p.busy && p.onClose()} />
        <div ref={ref} role="dialog" aria-modal="true" aria-labelledby="dlg-title" aria-label={p.label} tabIndex={-1} class={['dialog', 'sheet', 'dsheet', p.size, p.class].filter(Boolean).join(' ')}>
          <span class="grab" aria-hidden="true" />
          {p.onSubmit ? (
            <form
              style="display: contents"
              onSubmit={(e) => {
                e.preventDefault();
                if (!p.busy) p.onSubmit!();
              }}
            >
              {content}
            </form>
          ) : (
            content
          )}
        </div>
      </div>
    );
  }

  return (
    <div class="overlay" onMouseDown={(e) => e.target === e.currentTarget && !p.busy && p.onClose()}>
      <div ref={ref} role="dialog" aria-modal="true" aria-labelledby="dlg-title" aria-label={p.label} tabIndex={-1} class={['dialog', p.size, p.class].filter(Boolean).join(' ')}>
        {p.onSubmit ? (
          <form
            style="display: contents"
            onSubmit={(e) => {
              e.preventDefault();
              if (!p.busy) p.onSubmit!();
            }}
          >
            {content}
          </form>
        ) : (
          content
        )}
      </div>
    </div>
  );
}

/**
 * What every modal does: focus starts on first(el), Esc and Tab stay inside it,
 * and focus goes back where it was when it closes. Not while busy.
 */
export function useModal(ref: { current: HTMLElement | null }, onClose: () => void, isBusy: boolean | undefined, first: (el: HTMLElement) => HTMLElement) {
  const busy = useRef(isBusy);
  busy.current = isBusy;
  const close = useRef(onClose);
  close.current = onClose;

  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    const el = ref.current!;
    first(el).focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        if (!busy.current) close.current();
        return;
      }
      if (e.key !== 'Tab') return;
      const items = [...el.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((x) => !x.closest('[hidden]'));
      if (!items.length) return;
      const a = items[0];
      const z = items[items.length - 1];
      if (e.shiftKey && document.activeElement === a) {
        e.preventDefault();
        z.focus();
      } else if (!e.shiftKey && document.activeElement === z) {
        e.preventDefault();
        a.focus();
      }
    };
    // A control that gets disabled while focused (a submit button turning into
    // "Pulling…") drops focus to the page; Escape then goes to the topmost dialog.
    const onStray = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || (document.activeElement && document.activeElement !== document.body)) return;
      const dialogs = document.querySelectorAll('[role=dialog]');
      if (dialogs[dialogs.length - 1] !== el) return;
      if (!busy.current) close.current();
    };
    el.addEventListener('keydown', onKey);
    document.addEventListener('keydown', onStray);
    return () => {
      el.removeEventListener('keydown', onKey);
      document.removeEventListener('keydown', onStray);
      if (before && document.contains(before)) before.focus();
    };
  }, []);
}

export interface ConfirmProps {
  title: ComponentChildren;
  meta?: ComponentChildren;
  children?: ComponentChildren;
  confirmLabel: string;
  /** Red confirm: anything that destroys data or stops things. */
  danger?: boolean;
  /** Runs on confirm; the dialog stays open and shows the error if it throws. */
  onConfirm: () => Promise<unknown> | unknown;
  onClose: () => void;
  disabled?: boolean;
  note?: ComponentChildren;
  size?: 'sm' | 'md' | 'lg';
}

export function ConfirmDialog(p: ConfirmProps) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const run = async () => {
    setBusy(true);
    setErr('');
    try {
      await p.onConfirm();
      p.onClose();
    } catch (e) {
      setErr((e as Error).message || 'Something went wrong.');
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={p.title}
      meta={p.meta}
      onClose={p.onClose}
      busy={busy}
      size={p.size}
      // A destructive dialog opens with Cancel focused, so Enter doesn't delete.
      initialFocus={p.danger ? 'footer .btn.cancel' : undefined}
      footer={
        <>
          {p.note ? <span class="note">{p.note}</span> : null}
          <Button variant="cancel" onClick={p.onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant={p.danger ? 'danger' : 'primary'} onClick={run} busy={busy} disabled={p.disabled}>
            {p.confirmLabel}
          </Button>
        </>
      }
    >
      {p.children}
      {err ? <ErrorAlert>{err}</ErrorAlert> : null}
    </Dialog>
  );
}

// A host for dialogs opened from event handlers: openDialog(close => <ConfirmDialog …/>).
let seq = 0;
const open = signal<{ id: number; node: VNode }[]>([]);

export function openDialog(render: (close: () => void) => VNode) {
  const id = ++seq;
  const close = () => (open.value = open.value.filter((d) => d.id !== id));
  open.value = [...open.value, { id, node: render(close) }];
  return close;
}

export function closeAllDialogs() {
  open.value = [];
}

export function DialogHost() {
  return (
    <>
      {open.value.map((d) => (
        <div key={d.id}>{d.node}</div>
      ))}
    </>
  );
}
