// Images on a phone (boards Mobile · Images and Images, clean up): unused and
// dangling images first with the room they take, then those in use. The callout's
// Clean up opens a sheet with every unused image ticked; Remove deletes the ticked
// ones as the desktop's Remove does, one at a time.
import { useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { withHost } from '../../lib/hosts';
import type { Container } from '../../lib/containers';
import { ago, bytes, plural, shortId } from '../../lib/format';
import { type ImageRow, type ImageSummary, startPull } from '../../lib/images';
import { query, setQuery } from '../../lib/router';
import { runCommandFor } from '../../lib/run';
import type { HostList } from '../../lib/useHostList';
import { openDialog } from '../../components/Dialog';
import { HostLine } from '../../components/MobilePage';
import { ActionSheet, type SheetAction } from '../../components/RowMenu';
import { Sheet } from '../../components/Sheet';
import { Checkbox, ErrorAlert } from '../../components/form';
import { notify } from '../../components/Toasts';
import { DownloadIcon, LayersIcon, PlayIcon, TrashIcon } from '../../components/icons';
import { ImageDetails, RemoveImages, removeImageRows } from '../images/Images';
import { PullDialog } from '../images/PullDialog';
import { MobileResourceList, type ResGroup, type ResRow } from './MobileResourceList';
import { useUpdates } from '../../lib/updates';
import { ChevronRight } from '../../components/icons';

const who = (c: Container) => (c.project && c.service ? `${c.project}/${c.service}` : c.name);
const imageName = (r: ImageRow) => (r.dangling ? `<none> ${shortId(r.id)}` : r.key);
/** The sum over distinct images: two tags of one image take its room once. */
const sizeOf = (rows: ImageRow[]) => [...new Map(rows.map((r) => [r.id, r.size])).values()].reduce((a, b) => a + b, 0);

export function MobileImages(p: { host: string; list: HostList<ImageSummary[]>; rows?: ImageRow[]; usedBy: Map<string, Container[]>; reload: () => void }) {
  const { host, rows } = p;
  const users = (r: ImageRow) => p.usedBy.get(r.id) ?? [];
  // A newer tag of the same repository: what an unused one was replaced by.
  const newer = (r: ImageRow) =>
    rows
      ?.filter((o) => !o.dangling && o.repo === r.repo && o.id !== r.id && o.created > r.created)
      .sort((a, b) => b.created - a.created)[0];
  const subOf = (r: ImageRow) => {
    if (r.dangling) return 'left over from a build';
    const us = users(r);
    if (us.length) return `used by ${us.map(who).join(', ')}`;
    const n = newer(r);
    return `${n ? `replaced by ${n.tag}` : 'not used'} · ${ago(r.created * 1000)}`;
  };
  const unusedRows = rows?.filter((r) => !users(r).length) ?? [];
  const toRow = (r: ImageRow): ResRow => {
    const unused = !users(r).length;
    return {
      key: r.key,
      name: imageName(r),
      label: imageName(r),
      tag: r.dangling ? { text: 'Dangling', amber: true } : unused ? { text: 'Unused', amber: true } : undefined,
      sub: subOf(r),
      meta: bytes(r.size),
      unused,
      warn: unused,
      find: (r.key + ' ' + r.id.replace('sha256:', '')).toLowerCase(),
    };
  };
  const groups: ResGroup[] | undefined = rows && [
    { key: 'unused', title: 'Not used by any container', note: bytes(sizeOf(unusedRows)), rows: unusedRows.map(toRow) },
    { key: 'inuse', title: 'In use', note: String(rows.length - unusedRows.length), rows: rows.filter((r) => users(r).length).map(toRow) },
  ];

  const free = sizeOf(unusedRows);
  const replaced = unusedRows.filter((r) => !r.dangling && newer(r)).length;
  const other = unusedRows.filter((r) => !r.dangling && !newer(r)).length;
  const dangling = unusedRows.filter((r) => r.dangling).length;
  const parts = [
    replaced ? (replaced === 1 ? '1 old version' : `${replaced} old versions`) : '',
    other ? plural(other, 'unused image') : '',
    dangling ? (dangling === 1 ? '1 leftover build layer' : `${dangling} leftover build layers`) : '',
  ].filter(Boolean);
  const cleanUp = () => openDialog((close) => <CleanUpSheet host={host} rows={unusedRows} subOf={subOf} onDone={p.reload} onClose={close} />);

  const total = sizeOf(rows ?? []);
  const inspect = query.value.get('inspect');
  const detail = inspect ? rows?.find((r) => r.key === inspect) : undefined;
  const pull = () => openDialog((close) => <PullDialog host={host} onClose={close} />);

  return (
    <MobileResourceList
      title="Images"
      noun="images"
      host={host}
      sub={<HostLine host={host}>{rows ? `${plural(rows.length, 'image')} · ${bytes(total)} on disk` : null}</HostLine>}
      action={{ label: 'Pull', onClick: pull }}
      top={<UpdatesRow host={host} />}
      search={{ label: 'Filter images', placeholder: 'Name or tag' }}
      icon={<LayersIcon size={18} />}
      list={p.list}
      groups={groups}
      reload={p.reload}
      callout={unusedRows.length ? { title: `${bytes(free)} can be freed`, text: joinAnd(parts), action: 'Clean up', onAction: cleanUp } : undefined}
      empty={
        <div class="mnone">
          <b>No images yet</b>
          <span>Pull one from Docker Hub or another registry.</span>
          <button type="button" class="mhbtn" onClick={pull}>
            Pull
          </button>
        </div>
      }
    >
      {detail ? <ImageSheet key={detail.key} host={host} row={detail} users={users(detail)} sub={subOf(detail)} reload={p.reload} /> : null}
    </MobileResourceList>
  );
}

const joinAnd = (parts: string[]) => (parts.length < 2 ? parts.join('') : parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1]);

function ImageSheet(p: { host: string; row: ImageRow; users: Container[]; sub: string; reload: () => void }) {
  const r = p.row;
  const used = p.users.length > 0;
  const actions: SheetAction[] = [
    { label: 'Run…', icon: <PlayIcon size={18} />, href: withHost(`/run?command=${encodeURIComponent(runCommandFor(r.key))}`, p.host), primary: true },
  ];
  if (!r.dangling) {
    actions.push({
      label: 'Pull newer',
      icon: <DownloadIcon size={18} />,
      onSelect: () => startPull(p.host, [r.key]).catch((e) => notify.err("Couldn't start the pull", (e as ApiError).message)),
    });
  }
  actions.push({
    label: 'Remove…',
    icon: <TrashIcon size={18} />,
    danger: true,
    disabled: used,
    note: used ? `Used by ${p.users.map((c) => c.name).join(', ')}. Remove the container first.` : undefined,
    onSelect: () => openDialog((close) => <RemoveImages host={p.host} rows={[r]} onClose={close} onDone={p.reload} />),
  });
  return (
    <ActionSheet
      title={imageName(r)}
      label="Image details"
      sub={p.sub}
      icon={<LayersIcon size={20} />}
      body={<ImageDetails host={p.host} row={r} />}
      actions={actions}
      closeLabel="Close"
      onClose={() => setQuery({ inspect: null })}
    />
  );
}

/** Every unused image, ticked; Remove deletes the ticked ones. */
function CleanUpSheet(p: { host: string; rows: ImageRow[]; subOf: (r: ImageRow) => string; onDone: () => void; onClose: () => void }) {
  const [picked, setPicked] = useState(() => new Set(p.rows.map((r) => r.key)));
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const chosen = p.rows.filter((r) => picked.has(r.key));
  const toggle = (k: string, on: boolean) => {
    const s = new Set(picked);
    if (on) s.add(k);
    else s.delete(k);
    setPicked(s);
  };
  const run = async () => {
    setBusy(true);
    setErr('');
    try {
      await removeImageRows(p.host, chosen, p.onDone);
      p.onClose();
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  };
  return (
    <Sheet label="Remove unused images" onClose={p.onClose} busy={busy} class="msheet mclean">
      <div class="mcleanhead">
        <b>Remove unused images</b>
        <span>Nothing running uses these. You can pull them again later.</span>
      </div>
      <ul class="mcleanlist">
        {p.rows.map((r) => (
          <li key={r.key}>
            <Checkbox class="mcleanrow" checked={picked.has(r.key)} disabled={busy} onChange={(on) => toggle(r.key, on)}>
              <span class="mrestext">
                <span class="mresname mono">{imageName(r)}</span>
                <span class="mressub">{p.subOf(r)}</span>
              </span>
              <span class="mresmeta mono">{bytes(r.size)}</span>
            </Checkbox>
          </li>
        ))}
      </ul>
      <ErrorAlert>{err}</ErrorAlert>
      <button type="button" class="mdangerbtn" disabled={!chosen.length || busy} onClick={run}>
        {busy ? 'Removing…' : `Remove ${plural(chosen.length, 'image')}`}
      </button>
      <button type="button" class="mcancelbtn" disabled={busy} onClick={p.onClose}>
        Cancel
      </button>
    </Sheet>
  );
}

/** "Updates · 7 available ›": the Updates page, when the last check found any. */
function UpdatesRow({ host }: { host: string }) {
  const { data } = useUpdates(host);
  const n = data?.updates?.length ?? 0;
  if (!n) return null;
  return (
    <a class="mupdentry" href={withHost('/images/updates', host)}>
      <span>
        <b>Updates</b>
        <span>{plural(n, 'image update')} available</span>
      </span>
      <ChevronRight size={16} />
    </a>
  );
}
