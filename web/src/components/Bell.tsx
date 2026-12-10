// The bell: what agents noticed about containers and hosts, and the alerts on a full
// disk, image updates, failed jobs and new sign-ins, so whatever Docklet may push is
// here too. A sheet on a phone (MobileShell), a panel under the header's bell on a
// desktop. Both clear the same "new" dot, per browser.
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { type BellItem, bellItems, markNoticesSeen, unseenNotices } from '../lib/notices';
import { currentHost, manyHosts } from '../lib/hosts';
import { navigate, path } from '../lib/router';
import { ago } from '../lib/format';
import { BellIcon, ChevronRight } from './icons';

/** Opens what an item is about, on its host. */
export function openBellItem(n: BellItem) {
  if (n.host) currentHost.value = n.host;
  navigate(n.href!);
}

/** The list itself, newest first (its last 50). */
export function BellList(props: { onOpen: (n: BellItem) => void }) {
  const list = bellItems.value;
  if (!list.length) {
    return <p class="mempty">Nothing yet. Crash loops, out-of-memory kills, failing health checks, a full disk, image updates, failed jobs and new sign-ins show up here.</p>;
  }
  return (
    <ul>
      {list.map((n) => {
        const body = (
          <>
            <i style={`background: var(--${n.tone})`} />
            <span class="ntext">
              <b>{n.title}</b>
              {n.body ? <span>{n.body}</span> : null}
              <span class="nmeta">
                {manyHosts() && n.hostName ? `${n.hostName} · ` : ''}
                {ago(n.at)}
              </span>
            </span>
          </>
        );
        return (
          <li key={n.key}>
            {/* A host's agent going or coming back has nothing to open. */}
            {n.href ? (
              <button type="button" class="nrow" onClick={() => props.onOpen(n)}>
                {body}
                <ChevronRight size={16} />
              </button>
            ) : (
              <div class="nrow">{body}</div>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** The header's bell on a desktop, with its panel. */
export function DesktopBell() {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const unseen = unseenNotices.value;
  return (
    <>
      <button
        ref={btn}
        type="button"
        class="btn icon bellbtn"
        aria-label={unseen ? `Notifications, ${unseen} new` : 'Notifications'}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => {
          if (!open) markNoticesSeen();
          setOpen(!open);
        }}
      >
        <BellIcon />
        {unseen ? <span class="mnew" /> : null}
      </button>
      {open ? <BellPanel anchor={btn.current!} onClose={() => setOpen(false)} /> : null}
    </>
  );
}

function BellPanel(props: { anchor: HTMLElement; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; right: number } | null>(null);
  const at = useRef(path.peek());

  useLayoutEffect(() => {
    const a = props.anchor.getBoundingClientRect();
    setPos({ top: a.bottom + 6, right: Math.max(8, window.innerWidth - a.right) });
  }, []);

  useEffect(() => {
    const close = (e: MouseEvent) => {
      if (ref.current!.contains(e.target as Node) || props.anchor.contains(e.target as Node)) return;
      props.onClose();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      props.onClose();
      props.anchor.focus();
    };
    document.addEventListener('mousedown', close);
    window.addEventListener('resize', props.onClose);
    document.addEventListener('keydown', key, true);
    return () => {
      document.removeEventListener('mousedown', close);
      window.removeEventListener('resize', props.onClose);
      document.removeEventListener('keydown', key, true);
    };
  }, []);
  // Going somewhere (an item, the settings link) closes it.
  useEffect(() => {
    if (path.value !== at.current) props.onClose();
  }, [path.value]);

  // New ones while it's open are seen too.
  useEffect(() => markNoticesSeen(), [bellItems.value]);

  return (
    <div
      ref={ref}
      class="bellpop"
      role="dialog"
      aria-label="Notifications"
      style={pos ? `top: ${pos.top}px; right: ${pos.right}px` : 'visibility: hidden; top: 0; right: 0'}
    >
      <div class="bellhead">
        <h2>Notifications</h2>
        <a href="/settings/notifications" onClick={props.onClose}>
          Settings
        </a>
      </div>
      <BellList
        onOpen={(n) => {
          props.onClose();
          openBellItem(n);
        }}
      />
    </div>
  );
}
