// More (board Mobile · More, /more): the pages without a tab on a phone. The current
// host's card (Switch with two hosts or more), Resources with their counts, the
// Settings pages, and Sign out. On a wide window there's nothing here that the
// header doesn't have, so /more goes to Settings.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { dockerPath, hostPath } from '../lib/api';
import { currentHost, dotTone, hostById, hostLabel, hostStatus, hosts, isAway, manyHosts } from '../lib/hosts';
import { navigate } from '../lib/router';
import { session, signOut } from '../lib/session';
import { narrow } from '../lib/viewport';
import { useHostList } from '../lib/useHostList';
import { bytes } from '../lib/format';
import type { Container } from '../lib/containers';
import type { ImageSummary } from '../lib/images';
import { type ContainerSummary, type Volume, volumeMounts } from '../lib/volumes';
import { type Network, isBuiltIn } from '../lib/networks';
import { MobilePage } from '../components/MobilePage';
import { GroupList } from '../components/GroupList';
import { SRow } from '../components/SettingsRows';
import { HostSheet } from '../components/MobileShell';
import { openDialog } from '../components/Dialog';
import { notify } from '../components/Toasts';
import { BellIcon, ClockIcon, DiskIcon, GearIcon, HostsIcon, InfoIcon, LayersIcon, NetworkIcon, ShieldIcon } from '../components/icons';

export function More() {
  const wide = !narrow.value;
  useEffect(() => {
    if (wide) navigate('/settings', { replace: true });
  }, [wide]);
  if (wide) return null;
  const host = currentHost.value;
  return (
    <MobilePage title="More" class="mmore">
      <HostCard host={host} />
      <Resources host={host} />
      <SettingsGroup />
      <SignOut />
    </MobilePage>
  );
}

function HostCard(props: { host: string }) {
  const h = hostById(props.host);
  const parts = h ? [isAway(h) ? 'Offline' : hostStatus(h).word] : [];
  if (h?.status.dockerVersion) parts.push('Docker ' + h.status.dockerVersion);
  if (h) parts.push(h.local ? 'Local' : 'Remote');
  return (
    <div class="mhostcard">
      <a class="mhclink" href="/settings/hosts">
        <span class={'mbadge ' + (h && dotTone(h) === 'green' ? 'green' : 'amber')} aria-hidden="true">
          <HostsIcon size={22} />
        </span>
        <span class="mtitle">
          <b>{hostLabel(props.host)}</b>
          <span>{parts.join(' · ')}</span>
        </span>
      </a>
      {manyHosts() ? (
        <button type="button" class="mtextbtn" onClick={() => openDialog((close) => <HostSheet onClose={close} />)}>
          Switch
        </button>
      ) : null}
    </div>
  );
}

/** Images, Volumes and Networks with their counts; the unused images' size in amber. */
function Resources(props: { host: string }) {
  const host = props.host;
  const images = useHostList<ImageSummary[]>(host, dockerPath(host, 'images/json'), ['image']);
  const ctrs = useHostList<Container[]>(host, hostPath(host, 'containers'), ['container']);
  const raw = useHostList<ContainerSummary[]>(host, dockerPath(host, 'containers/json?all=1'), ['container']);
  const vols = useHostList<{ Volumes: Volume[] | null }>(host, dockerPath(host, 'volumes'), ['volume']);
  const nets = useHostList<Network[]>(host, dockerPath(host, 'networks'), ['network']);

  const img = useMemo(() => {
    if (!images.data || !ctrs.data) return undefined;
    const used = new Set(ctrs.data.map((c) => c.imageId));
    let unused = 0;
    let inUse = 0;
    for (const im of images.data) {
      if (used.has(im.Id)) inUse++;
      else unused += im.Size;
    }
    return { total: images.data.length, inUse, unused };
  }, [images.data, ctrs.data]);
  const vol = useMemo(() => {
    if (!vols.data || !raw.data) return undefined;
    const list = vols.data.Volumes ?? [];
    const mounts = volumeMounts(raw.data);
    return { total: list.length, unused: list.filter((v) => !mounts.get(v.Name)?.length).length };
  }, [vols.data, raw.data]);
  const net = nets.data ? { total: nets.data.length, builtIn: nets.data.filter(isBuiltIn).length } : undefined;

  return (
    <GroupList title="Resources">
      <SRow
        href="/images"
        nav
        icon={<LayersIcon size={20} />}
        label="Images"
        sub={img ? `${img.total} · ${img.inUse} in use` : ' '}
        value={img && img.unused > 0 ? `${bytes(img.unused)} unused` : undefined}
        valueTone="amber"
      />
      <SRow href="/volumes" nav icon={<DiskIcon size={20} />} label="Volumes" sub={vol ? `${vol.total} · ${vol.unused} unused` : ' '} />
      <SRow href="/networks" nav icon={<NetworkIcon size={20} />} label="Networks" sub={net ? `${net.total} · ${net.builtIn} built in` : ' '} />
    </GroupList>
  );
}

function SettingsGroup() {
  const s = session.value;
  const twoFactor = s?.authenticated ? s.account.twoFactor : undefined;
  const n = hosts.value?.length ?? 0;
  return (
    <GroupList title="Settings">
      <SRow href="/settings/general" nav icon={<GearIcon size={20} />} label="General" sub="Name, time zone, updates" />
      <SRow
        href="/settings/security"
        nav
        icon={<ShieldIcon size={20} />}
        label="Security"
        sub="Password, two-factor, sessions"
        value={twoFactor === undefined ? undefined : twoFactor ? '2FA on' : '2FA off'}
        valueTone={twoFactor ? 'green' : 'amber'}
      />
      <SRow href="/settings/notifications" nav icon={<BellIcon size={20} />} label="Notifications" sub="Push, channels, alert rules" />
      <SRow href="/settings/hosts" nav icon={<HostsIcon size={20} />} label="Hosts" sub="Agents and how they connect" value={n ? String(n) : undefined} />
      <SRow href="/settings/activity" nav icon={<ClockIcon size={20} />} label="Activity" sub="Sign-ins and changes" />
      <SRow href="/settings/about" nav icon={<InfoIcon size={20} />} label="About" sub="Version, updates, licences" />
    </GroupList>
  );
}

function SignOut() {
  const [busy, setBusy] = useState(false);
  const s = session.value;
  const version = hosts.value?.find((h) => h.local)?.status.agentVersion;
  const who = s?.authenticated ? s.email : '';
  return (
    <>
      <button
        type="button"
        class="msignout"
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          try {
            await signOut();
          } catch (e) {
            setBusy(false);
            notify.err("Couldn't sign out", (e as Error).message);
          }
        }}
      >
        {busy ? 'Signing out…' : 'Sign out'}
      </button>
      <p class="mfoot">
        {['Docklet' + (version ? ' ' + version : ''), who ? `signed in as ${who}` : ''].filter(Boolean).join(' · ')}
      </p>
    </>
  );
}
