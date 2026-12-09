// The phone's shell (board Mobile · Home): a top bar with the host, search and the
// notifications bell, and a tab bar at the bottom with Run raised in the middle.
// More is a page (/more) with the pages that don't get a tab.
import type { ComponentChildren } from 'preact';
import { useRef } from 'preact/hooks';
import { type Host, awayHost, containerHref, currentHost, dotTone, hostById, hostLabel, hostStatus, hosts, isAway, manyHosts } from '../lib/hosts';
import { type Notice, markNoticesSeen, noticeLog, unseenNotices } from '../lib/notices';
import { navigate, path } from '../lib/router';
import { ago } from '../lib/format';
import { Logo } from './Logo';
import { hostMeta, switchHost } from './HostSwitcher';
import { openDialog } from './Dialog';
import { Sheet } from './Sheet';
import { BellIcon, BoxIcon, CheckIcon, ChevronDown, ChevronRight, FolderIcon, HomeIcon, MoreIcon, PlusIcon, SearchIcon } from './icons';

// ---- top bar ----

/** "Online · Local", or for a remote host that's away, when it was last seen. */
function hostLine(h: Host | undefined) {
  if (!h) return '';
  if (isAway(h)) return `Offline · last seen ${ago(h.lastSeen)}`;
  return `${hostStatus(h).word} · ${h.local ? 'Local' : 'Remote'}`;
}

export function MobileHeader() {
  const host = currentHost.value;
  const h = hostById(host);
  const who = (
    <>
      <Logo size={28} />
      <span class="mhname">
        <b>{hostLabel(host)}</b>
        <span>
          {h ? <span class="dot" style={`background: var(--${dotTone(h)})`} /> : null}
          {hostLine(h)}
        </span>
      </span>
    </>
  );
  const unseen = unseenNotices.value;
  return (
    <header class="mheader">
      {manyHosts() ? (
        <button type="button" class="mhost" aria-label={`Host: ${hostLabel(host)}. Switch host`} onClick={() => openDialog((close) => <HostSheet onClose={close} />)}>
          {who}
          <ChevronDown size={12} />
        </button>
      ) : (
        <a class="mhost" href="/">
          {who}
        </a>
      )}
      <a class="mtool" aria-label="Search" href="/search">
        <SearchIcon size={20} />
      </a>
      <button
        type="button"
        class="mtool"
        aria-label={unseen ? `Notifications, ${unseen} new` : 'Notifications'}
        onClick={() => {
          openDialog((close) => <NoticesSheet onClose={close} />);
          markNoticesSeen();
        }}
      >
        <BellIcon size={20} />
        {unseen ? <span class="mnew" /> : null}
      </button>
    </header>
  );
}

// ---- notifications ----

const LEVEL: Record<Notice['level'], string> = { error: 'var(--red)', warn: 'var(--amber)', info: 'var(--blue)' };

/** The warnings and errors the panel has kept (its last 50), newest first. */
export function NoticesSheet(props: { onClose: () => void }) {
  const list = noticeLog.value;
  const open = (n: Notice) => {
    props.onClose();
    currentHost.value = n.host;
    navigate(containerHref(n.id, undefined, n.host));
  };
  return (
    <Sheet label="Notifications" onClose={props.onClose} class="mlist">
      <h2>Notifications</h2>
      {!list.length ? <p class="mempty">Nothing yet. Crash loops, out-of-memory kills and failing health checks show up here.</p> : null}
      <ul>
        {list.map((n) => {
          const body = (
            <>
              <i style={`background: ${n.kind === 'online' ? 'var(--green)' : LEVEL[n.level]}`} />
              <span class="ntext">
                <b>{n.title}</b>
                {n.body ? <span>{n.body}</span> : null}
                <span class="nmeta">
                  {manyHosts() ? `${n.hostName} · ` : ''}
                  {ago(n.at)}
                </span>
              </span>
            </>
          );
          return (
            <li key={`${n.n}@${n.at}`}>
              {/* A host's agent going or coming back has no container to open. */}
              {n.kind === 'offline' || n.kind === 'online' ? (
                <div class="nrow">{body}</div>
              ) : (
                <button type="button" class="nrow" onClick={() => open(n)}>
                  {body}
                  <ChevronRight size={16} />
                </button>
              )}
            </li>
          );
        })}
      </ul>
    </Sheet>
  );
}

// ---- hosts ----

/** The hosts as a sheet: Home's top bar, a page subtitle's host and More's Switch open it. */
export function HostSheet(props: { onClose: () => void }) {
  const host = currentHost.value;
  return (
    <Sheet label="Hosts" onClose={props.onClose} class="mlist">
      <h2>Switch host</h2>
      <ul>
        {(hosts.value ?? []).map((x) => (
          <li key={x.id}>
            <button
              type="button"
              class="nrow hrow"
              aria-current={x.id === host ? 'true' : undefined}
              onClick={() => {
                props.onClose();
                switchHost(x.id);
              }}
            >
              <i style={`background: var(--${dotTone(x)})`} />
              <span class="ntext">
                <b>{x.name}</b>
                <span>{hostMeta(x)}</span>
              </span>
              {x.id === host ? <CheckIcon size={18} /> : null}
            </button>
          </li>
        ))}
      </ul>
    </Sheet>
  );
}

// ---- which bars show ----

/** Pages with a phone layout of their own, under their own MobilePage header. "/x/*" is x and every page under it. */
/**
 * Which of the shell's bars show on a phone (PLAN-M7 section 2). The top bar shows
 * on Home only, where the host, search and the bell live; every other page draws
 * its own header. The tab bar shows except in the editor and on Search, which are
 * full screen, and while a page is in select mode, whose action bar takes its place.
 */
export function bars(p: string, selecting: boolean): { top: boolean; tabs: boolean } {
  return { top: p === '/', tabs: p !== '/files/edit' && p !== '/search' && !selecting };
}

// ---- tab bar ----

const under = (p: string, href: string) => p === href || p.startsWith(href + '/');

/** A circle that spreads across the bar from where it was pressed, then fades. */
function ripple(layer: HTMLElement | null, e: PointerEvent) {
  if (!layer || !e.isPrimary || e.button !== 0) return;
  if ((e.target as Element).closest('[aria-disabled=true]')) return;
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  const r = layer.getBoundingClientRect();
  const x = e.clientX - r.left;
  const y = e.clientY - r.top;
  // Big enough to reach the bar's farthest corner.
  const size = 2 * Math.hypot(Math.max(x, r.width - x), Math.max(y, r.height - y));
  const dot = document.createElement('i');
  dot.style.cssText = `left:${x - size / 2}px;top:${y - size / 2}px;width:${size}px;height:${size}px`;
  layer.appendChild(dot);
  setTimeout(() => dot.remove(), 700);
}

export function TabBar() {
  const p = path.value;
  const tab = (label: string, href: string, icon: ComponentChildren, on: boolean, cls = '') => (
    <a class={'mtab' + cls} href={href} aria-current={on ? 'page' : undefined}>
      <span class="mticon">{icon}</span>
      <span>{label}</span>
    </a>
  );
  const moreOn = ['/more', '/images', '/volumes', '/networks', '/settings'].some((h) => under(p, h));
  const away = awayHost.value;
  const waves = useRef<HTMLSpanElement>(null);
  return (
    // The empty touchstart handler makes iOS Safari apply :active, which the press effect uses.
    <nav class="mtabs" aria-label="Main" onTouchStart={() => {}} onPointerDown={(e) => ripple(waves.current, e)}>
      {/* The bar, with a bump for Run: the bump keeps its shape at any width and the bars either side stretch. */}
      <span class="mtbg" aria-hidden="true">
        <i />
        <b>
          {/* Runs 2px into the bars either side, so no seam shows where they meet on a half pixel. */}
          <svg width="98" height="19" viewBox="-2 0 98 19">
            <path d="M-2 18H0C16 18 20 0 47 0C74 0 78 18 94 18H96V19H-2Z" fill="#101114" />
            <path d="M-2 18.5H0C16 18.5 20 0.5 47 0.5C74 0.5 78 18.5 94 18.5H96" fill="none" stroke="#26282D" />
          </svg>
        </b>
        <i />
      </span>
      <span class="mtripple" ref={waves} aria-hidden="true" />
      {tab('Home', '/', <HomeIcon size={22} />, p === '/')}
      {tab('Containers', '/containers', <BoxIcon size={22} />, under(p, '/containers'))}
      {away ? (
        <span class="mtab run" aria-disabled="true" title={`${away.name} is offline`}>
          <span class="mticon">
            <PlusIcon size={22} />
          </span>
          <span>Run</span>
        </span>
      ) : (
        tab('Run', '/run', <PlusIcon size={22} />, under(p, '/run'), ' run')
      )}
      {tab('Files', '/files', <FolderIcon size={22} />, under(p, '/files'))}
      {tab('More', '/more', <MoreIcon size={22} />, moreOn)}
    </nav>
  );
}
