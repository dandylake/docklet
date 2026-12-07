// The phone's dialog: a panel that rises from the bottom with a grab handle. The
// backdrop and Esc close it, and it keeps focus as a dialog does.
import type { ComponentChildren } from 'preact';
import { useRef } from 'preact/hooks';
import { useModal } from './Dialog';

export function Sheet(props: { label: string; onClose: () => void; busy?: boolean; class?: string; children: ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useModal(ref, props.onClose, props.busy, (el) => el);
  return (
    <div class="sheetwrap">
      <button type="button" class="sheetback" aria-label="Close" tabIndex={-1} onClick={() => !props.busy && props.onClose()} />
      <div ref={ref} role="dialog" aria-modal="true" aria-label={props.label} tabIndex={-1} class={'sheet' + (props.class ? ' ' + props.class : '')}>
        <span class="grab" aria-hidden="true" />
        {props.children}
      </div>
    </div>
  );
}
