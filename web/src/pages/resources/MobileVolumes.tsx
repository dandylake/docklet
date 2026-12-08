// Volumes on a phone (board Mobile · Volumes): volumes nothing mounts first, then
// those in use, which open in Files on a tap. The callout names an unattached
// volume and its Review opens its sheet; with several, it shows them. Sizes come
// from the same on-demand calculation as the desktop's.
import { ago, bytes, plural, shortDate } from '../../lib/format';
import { backupUrl, locationHref, startDownload } from '../../lib/files';
import { query, setQuery } from '../../lib/router';
import type { HostList } from '../../lib/useHostList';
import { type Volume, type VolumeMount, displayName, volumeOrigin } from '../../lib/volumes';
import { openDialog } from '../../components/Dialog';
import { HostLine } from '../../components/MobilePage';
import { ActionSheet } from '../../components/RowMenu';
import { DiskIcon, DownloadIcon, FolderIcon, TrashIcon } from '../../components/icons';
import { CreateVolume, recalculate, RemoveVolumes, sizes, VolumeDetails } from '../volumes/Volumes';
import { MobileResourceList, type ResGroup, type ResRow } from './MobileResourceList';

export function MobileVolumes(p: { host: string; list: HostList<unknown>; vols?: Volume[]; mounts: Map<string, VolumeMount[]>; reload: () => void }) {
  const { host } = p;
  const sz = sizes.value[host];
  const known = sz && typeof sz === 'object' && 'size' in sz ? sz : undefined;
  const sizeOf = (v: Volume) => known?.size.get(v.Name);
  const ms = (v: Volume) => p.mounts.get(v.Name) ?? [];
  const vols = known && p.vols ? [...p.vols].sort((a, b) => (sizeOf(b) ?? -1) - (sizeOf(a) ?? -1) || a.Name.localeCompare(b.Name)) : p.vols;
  const unused = vols?.filter((v) => !ms(v).length) ?? [];
  const sumOf = (list: Volume[]) => (known ? list.reduce((a, v) => a + (sizeOf(v) ?? 0), 0) : undefined);

  const mountLine = (v: Volume) => {
    const list = ms(v);
    const first = list[0];
    const more = new Set(list.map((m) => m.container)).size - 1;
    return `${first.container} → ${first.path}${more > 0 ? ` +${more}` : ''}`;
  };
  const toRow = (v: Volume): ResRow => {
    const free = !ms(v).length;
    const size = sizeOf(v);
    return {
      key: v.Name,
      name: displayName(v),
      label: displayName(v),
      tag: free ? { text: 'Unused', amber: true } : undefined,
      sub: free ? `no container · created ${shortDate(v.CreatedAt)}` : mountLine(v),
      meta: size != null ? bytes(size) : undefined,
      unused: free,
      warn: free,
      find: [v.Name, volumeOrigin(v), ...ms(v).map((m) => m.container)].join(' ').toLowerCase(),
      href: free ? undefined : locationHref('vol:' + v.Name),
    };
  };
  const unusedSize = sumOf(unused);
  const groups: ResGroup[] | undefined = vols && [
    { key: 'unused', title: 'Not attached', note: unusedSize != null ? bytes(unusedSize) : undefined, rows: unused.map(toRow) },
    { key: 'inuse', title: 'In use', note: 'tap to browse files', rows: vols.filter((v) => ms(v).length).map(toRow) },
  ];

  let callout;
  if (unused.length === 1) {
    const v = unused[0];
    const size = sizeOf(v);
    callout = { title: `${displayName(v)} isn’t attached`, text: `${size != null ? bytes(size) + ' · ' : ''}created ${shortDate(v.CreatedAt)}`, action: 'Review', onAction: () => setQuery({ inspect: v.Name }) };
  } else if (unused.length > 1) {
    callout = { title: `${unused.length} volumes aren’t attached`, text: `${unusedSize != null ? bytes(unusedSize) + ' · ' : ''}nothing uses them`, action: 'Review', onAction: () => setQuery({ filter: 'unused' }) };
  }

  const total = sumOf(vols ?? []);
  const inspect = query.value.get('inspect');
  const detail = inspect ? vols?.find((v) => v.Name === inspect) : undefined;
  const create = () => openDialog((close) => <CreateVolume host={host} onClose={close} onCreated={(name) => setQuery({ inspect: name })} />);
  const foot =
    sz === 'loading' ? (
      'Calculating sizes…'
    ) : (
      <>
        {known ? `Sizes calculated ${ago(known.at)}` : sz && 'error' in sz ? <span class="red">Couldn't calculate sizes</span> : 'Sizes not calculated'} ·{' '}
        <button type="button" class="mtextbtn" onClick={() => recalculate(host)}>
          {known ? 'Recalculate' : 'Calculate'}
        </button>
      </>
    );

  return (
    <MobileResourceList
      title="Volumes"
      noun="volumes"
      host={host}
      sub={<HostLine host={host}>{vols ? [plural(vols.length, 'volume'), total != null ? bytes(total) : null].filter(Boolean).join(' · ') : null}</HostLine>}
      action={{ label: 'New', onClick: create }}
      search={{ label: 'Filter volumes', placeholder: 'Name or container' }}
      icon={<DiskIcon size={18} />}
      list={p.list}
      groups={groups}
      reload={p.reload}
      callout={callout}
      foot={vols?.length ? foot : undefined}
      empty={
        <div class="mnone">
          <b>No volumes yet</b>
          <span>Volumes keep container data across restarts and upgrades. Compose creates them for you, or make one here.</span>
          <button type="button" class="mhbtn" onClick={create}>
            New volume
          </button>
        </div>
      }
    >
      {detail ? <VolumeSheet key={detail.Name} host={host} vol={detail} mounts={ms(detail)} size={sizeOf(detail)} sizeOf={sizeOf} /> : null}
    </MobileResourceList>
  );
}

function VolumeSheet(p: { host: string; vol: Volume; mounts: VolumeMount[]; size?: number; sizeOf: (v: Volume) => number | undefined }) {
  const v = p.vol;
  const used = p.mounts.length > 0;
  const where = [...new Set(p.mounts.map((m) => m.container))];
  return (
    <ActionSheet
      title={displayName(v)}
      label="Volume details"
      sub={[used ? `In use by ${where.join(', ')}` : 'Not used by any container', p.size != null ? bytes(p.size) : null].filter(Boolean).join(' · ')}
      icon={<DiskIcon size={20} />}
      body={<VolumeDetails vol={v} mounts={p.mounts} />}
      actions={[
        { label: 'Browse files', icon: <FolderIcon size={18} />, href: locationHref('vol:' + v.Name), primary: true },
        { label: 'Download backup', icon: <DownloadIcon size={18} />, onSelect: () => startDownload(backupUrl(p.host, [v.Name])) },
        {
          label: 'Remove…',
          icon: <TrashIcon size={18} />,
          danger: true,
          disabled: used,
          note: used ? `Mounted in ${where.join(', ')}. Remove the container first.` : undefined,
          onSelect: () => openDialog((close) => <RemoveVolumes host={p.host} vols={[v]} sizeOf={p.sizeOf} onClose={close} />),
        },
      ]}
      closeLabel="Close"
      onClose={() => setQuery({ inspect: null })}
    />
  );
}
