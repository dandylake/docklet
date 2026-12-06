// The States board's "can't be browsed" card: a container whose image has no shell,
// find or stat (distroless and the like). Its filesystem still downloads whole, and
// its volumes open as volumes. Also the plainer state for a container that's stopped.
import { containerHref } from '../../lib/hosts';
import { useEffect, useState } from 'preact/hooks';
import { dockerPath, get } from '../../lib/api';
import { exportUrl, locationHref, startDownload } from '../../lib/files';
import type { Inspect } from '../../lib/inspect';
import { nameOf } from '../../lib/inspect';
import { BoxIcon } from '../../components/icons';

export function CantBrowse(p: { host: string; id: string; reason: 'no_tools' | 'not_running' }) {
  const [ins, setIns] = useState<Inspect | null>(null);
  useEffect(() => {
    get<Inspect>(dockerPath(p.host, `containers/${encodeURIComponent(p.id)}/json`)).then(setIns, () => {});
  }, [p.host, p.id]);
  const name = ins ? nameOf(ins) : p.id.slice(0, 12);
  const vols = (ins?.Mounts ?? []).filter((m) => m.Type === 'volume' && m.Name);
  const stopped = p.reason === 'not_running';
  return (
    <div class="cantbrowse">
      <div class="card" role="alert">
        <span class="cbhead">
          <BoxIcon size={20} style="color: var(--amber)" />
          <h2>{stopped ? `${name} isn't running` : `${name} can't be browsed file by file`}</h2>
        </span>
        <p>
          {stopped ? (
            'Docklet lists folders by running programs inside a container, so it has to be running. Start it to browse its files.'
          ) : (
            <>
              Its image{ins ? ` (${ins.Config.Image})` : ''} has no shell or <span class="mono">stat</span> program, which Docklet uses to list folders inside a container.
            </>
          )}
        </p>
        <div class="cbwhat">
          <b>What you can do</b>
          <span class="cbrow">
            <span>Download the whole filesystem as a .tar</span>
            <button type="button" class="btn sm" onClick={() => startDownload(exportUrl(p.host, p.id), name + '.tar')}>
              Download
            </button>
          </span>
          {vols.map((m) => (
            <span class="cbrow" key={m.Destination}>
              <span>
                Browse its volume <span class="mono">{m.Name}</span> → {m.Destination}
              </span>
              <a class="btn sm" href={locationHref('vol:' + m.Name)}>
                Open volume
              </a>
            </span>
          ))}
          {stopped ? (
            <span class="cbrow">
              <span>Start it from its page</span>
              <a class="btn sm" href={containerHref(name)}>
                Open {name}
              </a>
            </span>
          ) : null}
        </div>
      </div>
    </div>
  );
}
