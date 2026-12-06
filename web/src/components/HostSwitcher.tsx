// The host a page shows. With one host it's the plain name; with two or more the
// name opens a menu of hosts (status dot, Local or Remote, container count), and
// choosing one switches every host-scoped page to it.
import type { ComponentChildren } from 'preact';
import { ChevronDown } from './icons';
import { MenuButton, type MenuItem } from './Menu';
import { type Host, allHostsChosen, currentHost, dotTone, hostLabel, hostStatus, hosts, manyHosts, showingAll } from '../lib/hosts';
import { navigate, path, query, setQuery } from '../lib/router';
import { plural } from '../lib/format';

/** What one host's menu entry says under its name. */
export function hostMeta(h: Host) {
  const st = hostStatus(h);
  const parts = [h.local ? 'Local' : 'Remote'];
  if (st.word !== 'Online') parts.push(st.word);
  if (h.status.containers !== undefined) parts.push(plural(h.status.containers, 'container'));
  return parts.join(' · ');
}

/**
 * Makes another host the current one. A container's page and a Files location
 * belong to the host they came from, so those go to the list or Files' top.
 */
export function switchHost(id: string) {
  allHostsChosen.value = false;
  if (id === currentHost.peek()) return;
  const p = path.peek();
  if (p.startsWith('/containers/')) navigate('/containers');
  else if (p === '/files' && query.peek().has('t')) navigate('/files');
  else if (query.peek().has('host')) setQuery({ host: null });
  currentHost.value = id;
}

/** Shows every host on the dashboard and Containers. */
export function showAllHosts() {
  if (query.peek().has('host')) setQuery({ host: null });
  allHostsChosen.value = true;
}

/** all: the page has an All hosts view (the dashboard and Containers). */
export function HostSwitcher(props: { host: string; class?: string; all?: boolean }) {
  const showing = !!props.all && showingAll();
  const name = showing ? 'All hosts' : hostLabel(props.host);
  if (!manyHosts()) return <span class={props.class}>{name}</span>;
  const list = hosts.value ?? [];
  const items: MenuItem[] = [];
  if (props.all) {
    const n = list.reduce((sum, h) => sum + (h.status.containers ?? 0), 0);
    items.push(
      { label: 'All hosts', meta: `${plural(list.length, 'host')} · ${plural(n, 'container')}`, checked: showing, onSelect: showAllHosts, before: <span class="dot" style="background: transparent; box-shadow: inset 0 0 0 1.5px var(--muted)" /> },
      'sep',
    );
  }
  list.forEach((h) => items.push({
    label: h.name,
    meta: hostMeta(h),
    checked: !showing && h.id === props.host,
    before: <span class="dot" style={`background: var(--${dotTone(h)})`} />,
    onSelect: () => switchHost(h.id),
  }));
  return (
    <MenuButton class={'hostpick' + (props.class ? ' ' + props.class : '')} label={`Host: ${name}. Switch host`} title="Switch host" items={items} align="start">
      <span>{name}</span>
      <ChevronDown size={12} />
    </MenuButton>
  );
}

/**
 * A page's subtitle: its figures, and with more than one host the switcher before
 * them. With one host the figures stand alone, and the name shows while they load.
 */
export function HostSub(props: { host: string; children?: ComponentChildren }) {
  if (!manyHosts()) return <>{props.children ?? hostLabel(props.host)}</>;
  return (
    <>
      <HostSwitcher host={props.host} />
      {props.children ? <> · {props.children}</> : null}
    </>
  );
}
