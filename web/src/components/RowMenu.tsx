// A row's ⋮ on a phone: a button that opens a sheet of actions (boards Mobile ·
// Containers and Files › row actions). The sheet names the item, lists its actions
// in one rounded card (the first can be highlighted, destructive ones are red) and
// ends with Cancel. Choosing an action closes the sheet first, so a confirmation it
// opens stands on its own.
import type { ComponentChildren } from 'preact';
import { openDialog } from './Dialog';
import { Sheet } from './Sheet';
import { KebabIcon } from './icons';

export interface SheetAction {
  label: string;
  icon?: ComponentChildren;
  /** Right of the label: "48 MB", "→ media/thumbnails/". */
  meta?: ComponentChildren;
  href?: string;
  onSelect?: () => void;
  danger?: boolean;
  /** Highlighted: the action the item is most likely opened for. */
  primary?: boolean;
  disabled?: boolean;
  /** Why it's disabled, shown under the label. */
  note?: string;
}

export interface ActionSheetProps {
  title: ComponentChildren;
  label?: string;
  sub?: ComponentChildren;
  /** A tile left of the title: a file type icon. */
  icon?: ComponentChildren;
  actions: SheetAction[];
  /** Between the title and the actions: the details sheet's facts. */
  body?: ComponentChildren;
  /** The last button's word: Cancel, or Close on a details sheet. */
  closeLabel?: string;
  onClose: () => void;
}

export function ActionSheet(p: ActionSheetProps) {
  const label = p.label ?? (typeof p.title === 'string' ? p.title : 'Actions');
  return (
    <Sheet label={label} onClose={p.onClose} class={'msheet' + (p.body ? ' minspect' : '')}>
      <div class="mshead">
        {p.icon ? <span class="mstile">{p.icon}</span> : null}
        <span class="mstitle">
          <b>{p.title}</b>
          {p.sub != null ? <span>{p.sub}</span> : null}
        </span>
      </div>
      {p.body}
      <ul class="mactions">
        {p.actions.map((a) => {
          const cls = 'maction' + (a.danger ? ' danger' : '') + (a.primary ? ' primary' : '');
          const body = (
            <>
              {a.icon ? <span class="maicon">{a.icon}</span> : null}
              <span class="malabel">
                {a.label}
                {a.note ? <small>{a.note}</small> : null}
              </span>
              {a.meta != null ? <span class="mameta">{a.meta}</span> : null}
            </>
          );
          return (
            <li key={a.label}>
              {a.href && !a.disabled ? (
                <a class={cls} href={a.href} onClick={() => (p.onClose(), a.onSelect?.())}>
                  {body}
                </a>
              ) : (
                <button
                  type="button"
                  class={cls}
                  disabled={a.disabled}
                  onClick={() => {
                    p.onClose();
                    a.onSelect?.();
                  }}
                >
                  {body}
                </button>
              )}
            </li>
          );
        })}
      </ul>
      <button type="button" class="mcancelbtn" onClick={p.onClose}>
        {p.closeLabel ?? 'Cancel'}
      </button>
    </Sheet>
  );
}

/** Opens an action sheet from anywhere: a tap on an archive, a page's ⋯. */
export function openActions(o: Omit<ActionSheetProps, 'onClose'>) {
  return openDialog((close) => <ActionSheet {...o} onClose={close} />);
}

/** The ⋮ at the end of a row. actions is read when it's tapped, so it's never stale. */
export function RowMenu(props: Omit<ActionSheetProps, 'onClose' | 'actions'> & { actions: () => SheetAction[]; buttonLabel: string; class?: string; children?: ComponentChildren }) {
  const { actions, buttonLabel, class: cls, children, ...rest } = props;
  return (
    <button type="button" class={cls ?? 'mdots'} aria-label={buttonLabel} aria-haspopup="dialog" onClick={() => openActions({ ...rest, actions: actions() })}>
      {children ?? <KebabIcon />}
    </button>
  );
}
