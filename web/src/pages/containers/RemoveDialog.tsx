// "Remove nextcloud?" from the Dialogs board, also used for several containers
// at once (plan decision 4): what goes, what stays, and the anonymous volumes.
import { useEffect, useState } from 'preact/hooks';
import { dockerPath, get } from '../../lib/api';
import { bytes, plural } from '../../lib/format';
import { type Container, isUp, kindLabel, removeContainer } from '../../lib/containers';
import { ConfirmDialog } from '../../components/Dialog';
import { Checkbox } from '../../components/form';
import { Pill } from '../../components/Status';
import { notify } from '../../components/Toasts';
import { DOCKLET_SELF, isDocklet } from '../../lib/hosts';

interface Mount {
  Type: string;
  Name?: string;
  Destination: string;
}
interface VolUse {
  name: string;
  anon: boolean;
}

const ANON = /^[0-9a-f]{64}$/;

/**
 * Opens Remove for a selection, leaving Docklet's own container out: it can't remove
 * itself. With nothing else selected it says so instead.
 */
export function openRemove(host: string, cs: Container[], open: (cs: Container[]) => void) {
  if (cs.length && cs.every((c) => isDocklet(host, c))) notify.info("Docklet can't remove its own containers", DOCKLET_SELF);
  else open(cs);
}

export function RemoveDialog(props: { host: string; containers: Container[]; onClose: () => void; onRemoved?: () => void }) {
  const list = props.containers.filter((c) => !isDocklet(props.host, c));
  const kept = props.containers.filter((c) => isDocklet(props.host, c));
  const one = list.length === 1 ? list[0] : null;
  const up = list.filter((c) => isUp(c.kind) || c.kind === 'crashloop');
  const [vols, setVols] = useState<VolUse[] | null>(null);
  const [sizes, setSizes] = useState<Record<string, number>>({});
  const [anon, setAnon] = useState(false);

  useEffect(() => {
    let off = false;
    Promise.all(list.map((c) => get<{ Mounts: Mount[] }>(dockerPath(props.host, `containers/${encodeURIComponent(c.id)}/json`)).catch(() => ({ Mounts: [] as Mount[] }))))
      .then((all) => {
        if (off) return;
        const seen = new Map<string, VolUse>();
        for (const r of all) for (const m of r.Mounts ?? []) if (m.Type === 'volume' && m.Name) seen.set(m.Name, { name: m.Name, anon: ANON.test(m.Name) });
        setVols([...seen.values()]);
      });
    // Sizes come from Docker's disk usage, which can be slow on big hosts: show them if they arrive.
    const ctl = new AbortController();
    const t = setTimeout(() => ctl.abort(), 5000);
    get<{ Volumes?: { Name: string; UsageData?: { Size: number } }[] }>(dockerPath(props.host, 'system/df?type=volume'), { signal: ctl.signal })
      .then((df) => {
        if (off) return;
        const m: Record<string, number> = {};
        for (const v of df.Volumes ?? []) if (v.UsageData && v.UsageData.Size >= 0) m[v.Name] = v.UsageData.Size;
        setSizes(m);
      })
      .catch(() => {})
      .finally(() => clearTimeout(t));
    return () => {
      off = true;
      ctl.abort();
    };
  }, []);

  const named = (vols ?? []).filter((v) => !v.anon);
  const anons = (vols ?? []).filter((v) => v.anon);
  const anonSize = anons.reduce((s, v) => s + (sizes[v.name] ?? 0), 0);
  const anonKnown = anons.length > 0 && anons.every((v) => v.name in sizes);
  const size = (n: string) => (n in sizes ? ' · ' + bytes(sizes[n]) : '');
  const projects = [...new Set(list.map((c) => c.project).filter(Boolean))] as string[];

  const run = async () => {
    const failed: string[] = [];
    await Promise.all(
      list.map((c) =>
        removeContainer(props.host, c.id, { force: true, anonVolumes: anon }).catch((e: Error) => {
          failed.push(`${c.name}: ${e.message}`);
        }),
      ),
    );
    props.onRemoved?.();
    if (failed.length) throw new Error(failed.join('\n'));
    notify.ok(one ? `Removed ${one.name}` : `Removed ${plural(list.length, 'container')}`, anon && anons.length ? `Also deleted ${plural(anons.length, 'anonymous volume')}.` : undefined);
  };

  const confirmLabel = one ? (up.length ? 'Stop and remove' : 'Remove') : up.length ? `Stop and remove ${list.length}` : `Remove ${list.length}`;

  return (
    <ConfirmDialog
      title={one ? `Remove ${one.name}?` : `Remove ${plural(list.length, 'container')}?`}
      meta={one ? up.length ? <Pill tone="amber">{kindLabel(one).word}</Pill> : null : up.length ? <Pill tone="amber">{up.length} running</Pill> : null}
      confirmLabel={confirmLabel}
      danger
      onConfirm={run}
      onClose={props.onClose}
    >
      <p>
        {one
          ? `The container will be ${up.length ? 'stopped and ' : ''}deleted. Its image (${one.image}) stays.`
          : `These containers will be deleted${up.length ? `, stopping the ${up.length} that ${up.length === 1 ? 'is' : 'are'} running first` : ''}. Their images stay.`}
      </p>
      {kept.length ? (
        <p class="muted" style="font-size: 12px">
          {kept.map((c) => c.name).join(', ')} {kept.length === 1 ? 'stays' : 'stay'}: part of Docklet, which can't remove its own containers.
        </p>
      ) : null}
      {!one ? (
        <div class="inset" style="max-height: 180px; overflow: auto">
          {list.map((c) => {
            const k = kindLabel(c);
            return (
              <span key={c.id} style="display: flex; justify-content: space-between; gap: 10px; font-size: 12px">
                <span class="mono">{c.name}</span>
                <span style={`color: var(--${k.tone === 'gray' ? 'muted' : k.tone})`}>{k.word}</span>
              </span>
            );
          })}
        </div>
      ) : null}
      {vols === null ? (
        <div class="inset">
          <span style="font-size: 12px; font-weight: 500">Volumes</span>
          <span class="muted" style="font-size: 12px">
            Checking…
          </span>
        </div>
      ) : vols.length ? (
        <div class="inset">
          <span style="font-size: 12px; font-weight: 500">Volumes</span>
          {named.map((v) => (
            <span key={v.name} style="display: flex; justify-content: space-between; gap: 10px; font-size: 12px">
              <span class="mono" style="overflow-wrap: anywhere">
                {v.name}
              </span>
              <span class="green" style="flex: none">
                kept{size(v.name)}
              </span>
            </span>
          ))}
          {anons.length ? (
            <span style="display: flex; justify-content: space-between; gap: 10px; font-size: 12px">
              <span class="mono muted">{plural(anons.length, 'anonymous volume')}</span>
              <span class={anon ? 'red' : 'green'} style="flex: none">
                {anon ? 'deleted' : 'kept'}
                {anonKnown ? ' · ' + bytes(anonSize) : ''}
              </span>
            </span>
          ) : null}
        </div>
      ) : null}
      {anons.length ? (
        <Checkbox small checked={anon} onChange={setAnon}>
          Also delete {anons.length === 1 ? (one ? 'its anonymous volume' : 'their anonymous volume') : one ? `its ${anons.length} anonymous volumes` : `their ${anons.length} anonymous volumes`}
          {anonKnown ? ` (${bytes(anonSize)})` : ''}
        </Checkbox>
      ) : null}
      {projects.length ? (
        <div class="alert info">
          <b>i</b>
          <span>
            {projects.length === 1 && one ? (
              <>
                Part of Compose project <b>{projects[0]}</b>. Deploying the project again will recreate it.
              </>
            ) : (
              <>
                {projects.length === 1 ? 'Part of Compose project ' : 'Part of Compose projects '}
                <b>{projects.join(', ')}</b>. Deploying {projects.length === 1 ? 'the project' : 'a project'} again will recreate {projects.length === 1 && !one ? 'them' : 'its containers'}.
              </>
            )}
          </span>
        </div>
      ) : null}
    </ConfirmDialog>
  );
}
