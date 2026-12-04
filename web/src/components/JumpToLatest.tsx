// The floating "Jump to latest" button over a log or console that has stopped
// following. It sits over the scroll box but outside it, so it scrolls the box itself
// when the wheel turns over it.
import type { ComponentChildren, RefObject } from 'preact';
import { ArrowDownIcon } from './icons';

export function JumpToLatest(props: { box: RefObject<HTMLElement | null>; onClick: () => void; children?: ComponentChildren }) {
  return (
    <button
      type="button"
      class="jump"
      onClick={props.onClick}
      onWheel={(e) => {
        const k = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? (props.box.current?.clientHeight ?? 0) : 1;
        props.box.current?.scrollBy({ left: e.deltaX * k, top: e.deltaY * k });
      }}
    >
      <ArrowDownIcon size={13} />
      {props.children ?? 'Jump to latest'}
    </button>
  );
}
