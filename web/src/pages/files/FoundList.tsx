// Search in subfolders: what was found below the open folder, in place of its listing.
import type { Entry } from '../../lib/files';
import { fileKind } from '../../lib/files';
import { fileSize, fileTime, fullTime, plural } from '../../lib/format';
import { type FolderMatch, type FolderSearch, hitHref } from '../../lib/search';
import { type Column, Table } from '../../components/Table';
import { EmptyState } from '../../components/States';
import { FileIcon } from './FileIcon';

/** A match's path from the open folder: "web/compose.yaml". */
const below = (dir: string, p: string) => (dir === '/' ? p.slice(1) : p.slice(dir.length + 1));

export function FoundList(props: { host: string; t: string; dir: string; query: string; found: FolderSearch; go: (href: string) => void }) {
  const { host, t, dir, found } = props;
  const href = (m: FolderMatch) => hitHref({ kind: 'file', host, t, path: m.path, type: m.type, label: '', detail: '' });
  const rows = found.state === 'done' ? [...found.matches].sort((a, b) => a.path.localeCompare(b.path)) : undefined;
  const columns: Column<FolderMatch>[] = [
    {
      key: 'name',
      header: 'Name',
      cell: (m) => {
        const name = m.path.slice(m.path.lastIndexOf('/') + 1);
        const e = { name, type: m.type, size: m.size, mtime: m.mtime } as Entry;
        return (
          <a class="fname" href={href(m)} onClick={(ev) => (ev.preventDefault(), props.go(href(m)))}>
            <FileIcon kind={fileKind(e)} />
            <span class={'fn' + (m.type === 'dir' ? ' dir' : '')}>{below(dir, m.path)}</span>
          </a>
        );
      },
    },
    { key: 'size', header: 'Size', class: 'r mono nowrap text-2', cell: (m) => (m.type === 'dir' ? '—' : fileSize(m.size)) },
    { key: 'mtime', header: 'Modified', class: 'nowrap text-2', cell: (m) => <span title={fullTime(m.mtime)}>{fileTime(m.mtime)}</span> },
  ];

  let note: string;
  if (found.state === 'error') note = found.error?.code === 'no_tools' ? "Can't search this container: it has no find program." : (found.error?.message ?? "Couldn't search.");
  else if (found.state === 'done') note = `${plural(found.matches.length, 'match', 'matches')} below ${dir}` + (found.stopped ? ' · Stopped early, refine the search' : '');
  else note = `Searching below ${dir}…`;

  return (
    <>
      <div class={'found-note' + (found.state === 'error' || found.stopped ? ' warn' : '')} role="status">
        {note}
      </div>
      {found.state === 'error' ? null : (
        <Table
          label={'Found below ' + dir}
          columns={columns}
          rows={rows}
          rowKey={(m) => m.path}
          rowClass={() => 'h38'}
          minWidth={560}
          loadingLabel="Searching…"
          empty={<EmptyState title={`Nothing below ${dir} matches "${props.query.trim()}"`} />}
        />
      )}
    </>
  );
}
