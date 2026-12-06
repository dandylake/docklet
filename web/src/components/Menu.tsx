// The ⋯ menu. Opens below its button (above when there's no room), closes on
// Esc, outside click, scrolling the page under it or choosing an item; arrow keys move between items.
import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { CheckIcon, DotsIcon } from './icons';

export type MenuItem =
  | {
      label: string;
      onSelect: () => void;
      danger?: boolean;
      disabled?: boolean;
      title?: string;
      key?: string;
      /** Shown before the label (a status dot). */
      before?: ComponentChildren;
      /** A quiet second line under the label. */
      meta?: string;
      /** The chosen one of a set: the menu is a list of choices. */
      checked?: boolean;
    }
  | 'sep';

export function MenuButton(props: { label?: string; items: MenuItem[]; class?: string; children?: ComponentChildren; align?: 'start' | 'end'; title?: string }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button
        ref={btn}
        type="button"
        class={props.class ?? 'btn row icon'}
        aria-label={props.label ?? 'More actions'}
        title={props.title}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {props.children ?? <DotsIcon />}
      </button>
      {open ? <Menu anchor={btn.current!} items={props.items} align={props.align} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

function Menu(props: { anchor: HTMLElement; items: MenuItem[]; align?: 'start' | 'end'; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);

  useLayoutEffect(() => {
    const a = props.anchor.getBoundingClientRect();
    const m = ref.current!.getBoundingClientRect();
    let top = a.bottom + 4;
    if (top + m.height > window.innerHeight - 8) top = Math.max(8, a.top - m.height - 4);
    let left = props.align === 'start' ? Math.min(a.left, window.innerWidth - m.width - 8) : a.right - m.width;
    if (left < 8) left = Math.min(a.left, window.innerWidth - m.width - 8);
    setPos({ top, left });
    ref.current!.querySelector<HTMLButtonElement>('button:not([disabled])')?.focus();
  }, []);

  useEffect(() => {
    const close = (e: Event) => {
      if (e.type === 'mousedown' && (ref.current!.contains(e.target as Node) || props.anchor.contains(e.target as Node))) return;
      // Only scrolling that moves the button; a following log box scrolls all the time.
      if (e.type === 'scroll' && !(e.target as Node).contains?.(props.anchor)) return;
      props.onClose();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        props.onClose();
        props.anchor.focus();
      }
    };
    document.addEventListener('mousedown', close);
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    document.addEventListener('keydown', key, true);
    return () => {
      document.removeEventListener('mousedown', close);
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
      document.removeEventListener('keydown', key, true);
    };
  }, []);

  const move = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp' && e.key !== 'Home' && e.key !== 'End') return;
    e.preventDefault();
    const items = [...ref.current!.querySelectorAll<HTMLButtonElement>('button:not([disabled])')];
    const i = items.indexOf(document.activeElement as HTMLButtonElement);
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
    items[next]?.focus();
  };

  return (
    <div ref={ref} class="menu" role="menu" onKeyDown={move} style={pos ? `top: ${pos.top}px; left: ${pos.left}px` : 'visibility: hidden; top: 0; left: 0'}>
      {props.items.map((it, i) =>
        it === 'sep' ? (
          <hr key={i} />
        ) : (
          <button
            key={it.label}
            type="button"
            role={it.checked === undefined ? 'menuitem' : 'menuitemradio'}
            aria-checked={it.checked}
            class={[it.danger ? 'danger' : '', it.meta ? 'rich' : ''].filter(Boolean).join(' ') || undefined}
            disabled={it.disabled}
            title={it.title}
            onClick={() => {
              props.onClose();
              it.onSelect();
            }}
          >
            {it.meta || it.before ? (
              <>
                {it.before}
                <span class="mtext">
                  <span>{it.label}</span>
                  {it.meta ? <span class="mmeta">{it.meta}</span> : null}
                </span>
                {it.checked ? <CheckIcon /> : null}
              </>
            ) : it.key ? (
              <>
                <span>{it.label}</span>
                <span class="mkey">{it.key}</span>
              </>
            ) : (
              it.label
            )}
          </button>
        ),
      )}
    </div>
  );
}
