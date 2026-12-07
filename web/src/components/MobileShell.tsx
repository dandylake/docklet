// The phone's shell (board Mobile · Home): a top bar with the host, search and the
// notifications bell, and a tab bar at the bottom with Run raised in the middle.
// More holds the pages that don't get a tab.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { type Host, awayHost, containerHref, currentHost, dotTone, hostById, hostLabel, hostStatus, hosts, isAway, manyHosts } from '../lib/hosts';
import { type Notice, markNoticesSeen, noticeLog, unseenNotices } from '../lib/notices';
import { navigate, path } from '../lib/router';
import { ago } from '../lib/format';
import { Logo } from './Logo';
import { GlobalSearch } from './GlobalSearch';
import { MenuButton, type MenuItem } from './Menu';
import { hostMeta, switchHost } from './HostSwitcher';
import { openDialog } from './Dialog';
import { Sheet } from './Sheet';
import { BellIcon, BoxIcon, ChevronDown, ChevronRight, DiskIcon, FolderIcon, GearIcon, HomeIcon, LayersIcon, MoreIcon, NetworkIcon, PlusIcon, SearchIcon } from './icons';

// ---- top bar ----

/** "Online · Local", or for a remote host that's away, when it was last seen. */
function hostLine(h: Host | undefined) {
  if (!h) return '';
  if (isAway(h)) return `Offline · last seen ${ago(h.lastSeen)}`;
  return `${hostStatus(h).word} · ${h.local ? 'Local' : 'Remote'}`;
}

export function MobileHeader() {
  const [searching, setSearching] = useState(false);
  const p = path.value;
  // A search result opens a page: the bar goes back to the host.
  useEffect(() => setSearching(false), [p]);

  if (searching) {
    return (
      <header class="mheader searching">
        <GlobalSearch autoFocus onLeave={() => setSearching(false)} />
        <button type="button" class="mcancel" onClick={() => setSearching(false)}>
          Cancel
        </button>
      </header>
    );
  }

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
  const items: MenuItem[] = (hosts.value ?? []).map((x) => ({
    label: x.name,
    meta: hostMeta(x),
    checked: x.id === host,
    before: <span class="dot" style={`background: var(--${dotTone(x)})`} />,
    onSelect: () => switchHost(x.id),
  }));
  const unseen = unseenNotices.value;
  return (
    <header class="mheader">
      {manyHosts() ? (
        <MenuButton class="mhost" label={`Host: ${hostLabel(host)}. Switch host`} items={items} align="start">
          {who}
          <ChevronDown size={12} />
        </MenuButton>
      ) : (
        <a class="mhost" href="/">
          {who}
        </a>
      )}
      <button type="button" class="mtool" aria-label="Search" onClick={() => setSearching(true)}>
        <SearchIcon size={20} />
      </button>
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

// ---- tab bar ----

const MORE: [string, string, ComponentChildren][] = [
  ['Images', '/images', <LayersIcon size={20} />],
  ['Volumes', '/volumes', <DiskIcon size={20} />],
  ['Networks', '/networks', <NetworkIcon size={20} />],
  ['Settings', '/settings/security', <GearIcon size={20} />],
];

function MoreSheet(props: { onClose: () => void }) {
  const p = path.value;
  return (
    <Sheet label="More" onClose={props.onClose} class="mlist">
      <h2>More</h2>
      <ul>
        {MORE.map(([label, href, icon]) => (
          <li key={label}>
            <a class="nrow" href={href} onClick={props.onClose} aria-current={p.startsWith(href.replace(/\/security$/, '')) ? 'page' : undefined}>
              <span class="micon">{icon}</span>
              <span class="ntext">
                <b>{label}</b>
              </span>
              <ChevronRight size={16} />
            </a>
          </li>
        ))}
      </ul>
    </Sheet>
  );
}

const under = (p: string, href: string) => p === href || p.startsWith(href + '/');

export function TabBar() {
  const p = path.value;
  const tab = (label: string, href: string, icon: ComponentChildren, on: boolean, cls = '') => (
    <a class={'mtab' + cls} href={href} aria-current={on ? 'page' : undefined}>
      <span class="mticon">{icon}</span>
      <span>{label}</span>
    </a>
  );
  const moreOn = ['/images', '/volumes', '/networks', '/settings'].some((h) => under(p, h));
  const away = awayHost.value;
  return (
    <nav class="mtabs" aria-label="Main">
      {/* The bar, with a bump for Run: the bump keeps its shape at any width and the bars either side stretch. */}
      <span class="mtbg" aria-hidden="true">
        <i />
        <b>
          <svg width="94" height="19" viewBox="0 0 94 19">
            <path d="M0 18C16 18 20 0 47 0C74 0 78 18 94 18V19H0Z" fill="#101114" />
            <path d="M0 18.5C16 18.5 20 0.5 47 0.5C74 0.5 78 18.5 94 18.5" fill="none" stroke="#26282D" />
          </svg>
        </b>
        <i />
      </span>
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
      <button type="button" class="mtab" aria-current={moreOn ? 'page' : undefined} aria-haspopup="dialog" onClick={() => openDialog((close) => <MoreSheet onClose={close} />)}>
        <span class="mticon">
          <MoreIcon size={22} />
        </span>
        <span>More</span>
      </button>
    </nav>
  );
}
