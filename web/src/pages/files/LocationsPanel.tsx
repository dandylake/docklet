// The Locations panel (board 08): the host, then its folders, volumes and running
// containers. Volumes show their size once disk usage has been calculated. Other
// hosts sit below as rows that open their locations.
import { useEffect } from 'preact/hooks';
import { HostSwitcher, switchHost } from '../../components/HostSwitcher';
import { BoxIcon, DiskIcon } from '../../components/icons';
import { type Locations, locationHref, shortSize } from '../../lib/files';
import { dotTone, hostById, hosts, isAway } from '../../lib/hosts';
import { locations, refreshLocations } from './Files';

const FolderIcon = () => (
  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
  </svg>
);


export function LocationsPanel(props: { host: string; locs: Locations | undefined; error?: string; current: string }) {
  const { locs, current } = props;
  const h = hostById(props.host);
  const item = (t: string, name: string, icon: preact.ComponentChildren, meta: string, title?: string, off?: boolean) => (
    <a key={t} href={locationHref(t)} class={'loc' + (t === current ? ' on' : '') + (off ? ' off' : '')} aria-current={t === current ? 'page' : undefined} title={title}>
      {icon}
      <span class="lname">{name}</span>
      <span class="lmeta">{meta}</span>
    </a>
  );
  return (
    <nav class="locs" aria-label="Locations">
      <div class="lhost">
        <b>
          <HostSwitcher host={props.host} />
        </b>
        <span class="host-dot">
          <span class="dot" style={`width: 6px; height: 6px; background: var(--${h ? dotTone(h) : 'green'})`} />
          {h?.local === false ? 'Remote' : 'Local'}
        </span>
      </div>
      {props.error ? <span class="lnote">{props.error}</span> : null}
      {locs?.folders.length ? <span class="lgroup">FOLDERS</span> : null}
      {locs?.folders.map((f) => item(f.t, f.name, <FolderIcon />, f.path, f.error))}
      {locs?.docker ? <span class="lnote">Can't reach Docker, so volumes and containers aren't listed. Host folders still work.</span> : null}
      {locs?.volumes.length ? <span class="lgroup">VOLUMES</span> : null}
      {locs?.volumes.map((v) => item(v.t, v.name, <DiskIcon size={15} />, v.inUse ? shortSize(v.size) : 'unused', v.project ? `Compose project · ${v.project}` : undefined))}
      {locs?.containers.length ? <span class="lgroup">CONTAINERS</span> : null}
      {locs?.containers.map((c) =>
        item(c.t, c.name, <BoxIcon size={15} />, '', c.browsable === false ? "This container has no find or stat program, so its files can't be browsed." : c.image, c.browsable === false),
      )}
      {locs && !locs.docker && !locs.folders.length && !locs.volumes.length && !locs.containers.length ? <span class="lnote">No folders, volumes or running containers.</span> : null}
      <OtherHosts host={props.host} />
    </nav>
  );
}

/** "nas-01 · Remote · 6 locations ›": opens that host's Files. */
function OtherHosts(props: { host: string }) {
  const others = (hosts.value ?? []).filter((h) => h.id !== props.host);
  const ids = others.map((h) => h.id + (isAway(h) ? ':away' : '')).join(',');
  useEffect(() => {
    for (const h of others) if (!isAway(h) && !locations.peek()[h.id]?.data) void refreshLocations(h.id);
  }, [ids]);
  if (!others.length) return null;
  return (
    <div class="lothers">
      {others.map((h) => {
        const l = locations.value[h.id]?.data;
        const n = l ? l.folders.length + l.volumes.length + l.containers.length : undefined;
        const what = isAway(h) ? 'offline' : n === undefined ? (h.local ? 'Local' : 'Remote') : `${h.local ? 'Local' : 'Remote'} · ${n} ${n === 1 ? 'location' : 'locations'}`;
        return (
          <button key={h.id} type="button" class="lother" onClick={() => switchHost(h.id)} title={`Open ${h.name}'s files`}>
            <b>{h.name}</b>
            <span>{what} ›</span>
          </button>
        );
      })}
    </div>
  );
}
