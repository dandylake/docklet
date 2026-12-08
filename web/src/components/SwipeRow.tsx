// A row that slides left under a finger to show two actions (board Mobile ·
// Containers: Restart and Stop). It's a shortcut only: the same actions are in the
// row's ⋮ sheet, so the revealed buttons are hidden from screen readers and the
// keyboard. One row is open at a time; a tap elsewhere or a scroll closes it.
import type { ComponentChildren } from 'preact';
import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';

export interface SwipeAction {
  label: string;
  icon: ComponentChildren;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
}

/** Each action button's width; the row slides by all of them. */
export const ACTION_W = 76;

/** Where a released row settles: open past a third of the way, closed otherwise. */
export function settle(offset: number, width: number) {
  return offset < -width / 3 ? -width : 0;
}

/** The row that's open now; opening another closes it. */
const openRow = signal<object | null>(null);

export function SwipeRow(props: { actions: SwipeAction[]; disabled?: boolean; class?: string; children: ComponentChildren }) {
  const me = useRef({}).current;
  const width = ACTION_W * props.actions.length;
  const [offset, setOffset] = useState(0);
  const [dragging, setDragging] = useState(false);
  const start = useRef<{ x: number; y: number; base: number; axis: '' | 'x' | 'y' } | null>(null);
  const root = useRef<HTMLDivElement>(null);
  const open = offset !== 0 && !dragging;

  // Another row opening, a tap outside or scrolling closes this one.
  useEffect(() => {
    if (openRow.value !== me && offset !== 0 && !dragging) setOffset(0);
  }, [openRow.value]);
  useEffect(() => {
    if (!open) return;
    const away = (e: Event) => {
      if (!root.current?.contains(e.target as Node)) setOffset(0);
    };
    const scroll = () => setOffset(0);
    document.addEventListener('touchstart', away, true);
    document.addEventListener('mousedown', away, true);
    document.addEventListener('scroll', scroll, true);
    return () => {
      document.removeEventListener('touchstart', away, true);
      document.removeEventListener('mousedown', away, true);
      document.removeEventListener('scroll', scroll, true);
    };
  }, [open]);

  const onStart = (e: TouchEvent) => {
    if (props.disabled || e.touches.length !== 1) return;
    const t = e.touches[0];
    start.current = { x: t.clientX, y: t.clientY, base: offset, axis: '' };
  };
  const onMove = (e: TouchEvent) => {
    const s = start.current;
    if (!s) return;
    const t = e.touches[0];
    const dx = t.clientX - s.x;
    const dy = t.clientY - s.y;
    if (!s.axis) {
      if (Math.abs(dx) < 8 && Math.abs(dy) < 8) return;
      s.axis = Math.abs(dx) > Math.abs(dy) ? 'x' : 'y';
      if (s.axis === 'x') {
        setDragging(true);
        openRow.value = me;
      }
    }
    if (s.axis !== 'x') return;
    setOffset(Math.max(-width, Math.min(0, s.base + dx)));
  };
  const onEnd = () => {
    const s = start.current;
    start.current = null;
    if (!s || s.axis !== 'x') return;
    setDragging(false);
    setOffset((o) => settle(o, width));
  };

  return (
    <div ref={root} class={'mswipe' + (props.class ? ' ' + props.class : '')}>
      {offset !== 0 ? (
        <div class="mswacts" aria-hidden="true" style={`width: ${width}px`}>
          {props.actions.map((a) => (
            <button
              key={a.label}
              type="button"
              tabIndex={-1}
              class={a.danger ? 'danger' : undefined}
              disabled={a.disabled}
              onClick={() => {
                setOffset(0);
                a.onSelect();
              }}
            >
              {a.icon}
              {a.label}
            </button>
          ))}
        </div>
      ) : null}
      <div
        class={'mswfront' + (dragging ? ' dragging' : '')}
        style={offset ? `transform: translateX(${offset}px)` : undefined}
        onTouchStart={onStart}
        onTouchMove={onMove}
        onTouchEnd={onEnd}
        onTouchCancel={onEnd}
        // A tap on an open row closes it rather than opening the row.
        onClickCapture={(e) => {
          if (open) {
            e.preventDefault();
            e.stopPropagation();
            setOffset(0);
          }
        }}
      >
        {props.children}
      </div>
    </div>
  );
}
