import { ApiError } from './api';
import { describe, expect, it } from 'vitest';
import { archiveBadge, crumbs, downloadUrl, type Entry, fileKind, joinPath, openAction, parentPath, realPath, selectionLabel, shortSize, sortEntries, nameProblem, stemEnd, freeName, archiveStem, withFormat, octal, parseOctal, symbolic, hasBit, flipBit, idLabel, parseId, existing, mountHref, backupUrl, exportUrl } from './files';
import { fileSize, fileTime } from './format';

const e = (name: string, type: Entry['type'] = 'file', extra: Partial<Entry> = {}): Entry => ({
  name, type, size: 0, mtime: 0, mode: 0o644, perm: '-rw-r--r--', uid: 0, gid: 0, owner: 'root', group: 'root', ...extra,
});

describe('files', () => {
  it('builds paths', () => {
    expect(joinPath('/', 'www')).toBe('/www');
    expect(joinPath('/www', 'site')).toBe('/www/site');
    expect(parentPath('/www/site')).toBe('/www');
    expect(parentPath('/www')).toBe('/');
    expect(parentPath('/')).toBe('/');
    expect(crumbs('files', '/www/site-v2')).toEqual([
      { name: 'files', path: '/' },
      { name: 'www', path: '/www' },
      { name: 'site-v2', path: '/www/site-v2' },
    ]);
    // Known issue 2: the real path never includes the location's name.
    expect(realPath('/data', '/www/archive')).toBe('/data/www/archive');
    expect(realPath('/data/', '/')).toBe('/data/');
    expect(realPath('', '/etc/nginx')).toBe('/etc/nginx');
  });

  it('knows file kinds', () => {
    expect(fileKind(e('assets', 'dir'))).toBe('folder');
    expect(fileKind(e('latest', 'link', { targetType: 'dir' }))).toBe('folder');
    expect(fileKind(e('gone', 'link', { targetType: '' }))).toBe('link');
    expect(fileKind(e('site-v2.zip'))).toBe('archive');
    expect(fileKind(e('.env'))).toBe('secret');
    expect(fileKind(e('logo.png'))).toBe('image');
    expect(fileKind(e('compose.yaml'))).toBe('code');
    expect(fileKind(e('Dockerfile'))).toBe('code');
    expect(fileKind(e('README.md'))).toBe('file');
    expect(archiveBadge('backup-2026-11-30.tar.gz')).toBe('tar.gz');
    expect(archiveBadge('dump.sql.gz')).toBe('gz');
    expect(archiveBadge('notes.txt')).toBe('');
  });

  it('sorts folders first, names naturally', () => {
    const list = [e('file10'), e('b', 'dir'), e('file2', 'file', { size: 5 }), e('A', 'dir'), e('big', 'file', { size: 9 })];
    expect(sortEntries(list, { key: 'name', desc: false }).map((x) => x.name)).toEqual(['A', 'b', 'big', 'file2', 'file10']);
    expect(sortEntries(list, { key: 'name', desc: true }).map((x) => x.name)).toEqual(['b', 'A', 'file10', 'file2', 'big']);
    expect(sortEntries(list, { key: 'size', desc: true }).map((x) => x.name)).toEqual(['A', 'b', 'big', 'file2', 'file10']);
  });

  it('labels a selection', () => {
    expect(selectionLabel([e('a', 'file', { size: 14.2 * 1024 * 1024 })])).toBe('1 selected (14.2 MB)');
    expect(selectionLabel([e('a', 'dir'), e('b', 'dir')])).toBe('2 selected');
    expect(selectionLabel([])).toBe('');
  });

  it('decides what Open does', () => {
    expect(openAction('local', 'host:files', '/www', e('css', 'dir'))).toEqual({ kind: 'folder', path: '/www/css' });
    expect(openAction('local', 'host:files', '/', e('logo.png'))).toEqual({ kind: 'preview', url: '/api/hosts/local/fs/download?t=host%3Afiles&path=%2Flogo.png&inline=1' });
    expect(openAction('local', 'host:files', '/', e('nginx.conf')).kind).toBe('edit');
    expect(openAction('local', 'host:files', '/', e('gone', 'link', { target: '/nowhere', targetType: '' })).kind).toBe('none');
  });

  it('builds download links', () => {
    expect(downloadUrl('local', 'host:files', '/www', [e('a.txt')])).toBe('/api/hosts/local/fs/download?t=host%3Afiles&path=%2Fwww%2Fa.txt');
    expect(downloadUrl('local', 'host:files', '/www', [e('css', 'dir')])).toBe('/api/hosts/local/fs/download?t=host%3Afiles&path=%2Fwww%2Fcss&format=zip');
    expect(downloadUrl('local', 'host:files', '/www', [e('a'), e('b')], 'tar.gz')).toBe('/api/hosts/local/fs/download?t=host%3Afiles&dir=%2Fwww&name=a&name=b&format=tar.gz');
  });

  it('formats sizes and times', () => {
    expect(shortSize(2.4 * 1024 ** 3)).toBe('2.4G');
    expect(shortSize(210 * 1024 ** 2)).toBe('210M');
    expect(shortSize(-1)).toBe('');
    expect([1229, 18842, 211 * 1024 ** 2, 412, 1023.97 * 1024].map(fileSize)).toEqual(['1.2 KB', '18.4 KB', '211 MB', '412 B', '1.0 MB']);
    const now = new Date(2026, 11, 4, 12, 0);
    expect(fileTime(new Date(2026, 11, 4, 5, 22), now)).toBe('Today 05:22');
    expect(fileTime(new Date(2026, 11, 3, 21, 40), now)).toBe('Yesterday 21:40');
    expect(fileTime(new Date(2026, 11, 1, 9, 0), now)).toBe('3 days ago');
    expect(fileTime(new Date(2026, 10, 12), now)).toBe('12 Nov');
    expect(fileTime(new Date(2025, 10, 12), now)).toBe('12 Nov 2025');
  });
});

describe('names', () => {
  const here = [e('css', 'dir'), e('index.html')];
  it('explains what is wrong with a name', () => {
    expect(nameProblem('', here)).toBe('Enter a name.');
    expect(nameProblem('a/b', here)).toBe("Names can't contain /.");
    expect(nameProblem('..', here)).toBe(".. can't be used as a name.");
    expect(nameProblem('x'.repeat(256), here)).toBe('Names can be at most 255 bytes long.');
    expect(nameProblem('css', here)).toBe('A folder named css already exists here.');
    expect(nameProblem('index.html', here)).toBe('A file named index.html already exists here.');
    expect(nameProblem('index.html', here, 'index.html')).toBe('');
    expect(nameProblem('Index.html', here)).toBe('');
  });
  it('selects up to the extension when renaming', () => {
    expect(stemEnd('index.html', false)).toBe(5);
    expect(stemEnd('backup.tar.gz', false)).toBe(6);
    expect(stemEnd('.env', false)).toBe(4);
    expect(stemEnd('Makefile', false)).toBe(8);
    expect(stemEnd('my.folder', true)).toBe(9);
  });
  it('finds a free name', () => {
    expect(freeName('site-v2', new Set(['a']))).toBe('site-v2');
    expect(freeName('site-v2', new Set(['site-v2', 'site-v2 (2)']))).toBe('site-v2 (3)');
    expect(freeName('site.zip', new Set(['site.zip']), false)).toBe('site (2).zip');
  });
  it('names archives', () => {
    expect(archiveStem('site-v2.zip')).toBe('site-v2');
    expect(archiveStem('backup-2026-11-30.tar.gz')).toBe('backup-2026-11-30');
    expect(withFormat('assets.zip', 'tar.gz')).toBe('assets.tar.gz');
    expect(withFormat('assets.tar.gz', 'tar')).toBe('assets.tar');
    expect(withFormat('assets', 'zip')).toBe('assets.zip');
  });
});

describe('permissions', () => {
  it('reads and flips bits', () => {
    expect(hasBit(0o754, 'owner', 'run')).toBe(true);
    expect(hasBit(0o754, 'group', 'write')).toBe(false);
    expect(hasBit(0o754, 'others', 'read')).toBe(true);
    expect(octal(flipBit(0o755, 'group', 'write'))).toBe('0775');
  });
  it('shows octal and symbolic forms', () => {
    expect(octal(0o755)).toBe('0755');
    expect(octal(0o2775)).toBe('2775');
    expect(symbolic(0o755)).toBe('rwxr-xr-x');
    expect(symbolic(0o4755)).toBe('rwsr-xr-x');
    expect(symbolic(0o1777)).toBe('rwxrwxrwt');
    expect(symbolic(0o2640)).toBe('rw-r-S---');
    expect(parseOctal('644')).toBe(0o644);
    expect(parseOctal('0755')).toBe(0o755);
    expect(parseOctal('9')).toBe(null);
    expect(parseOctal('07777')).toBe(null);
  });
  it('reads owner fields', () => {
    expect(idLabel(1000, 'deploy')).toBe('1000 (deploy)');
    expect(idLabel(0, '0')).toBe('0');
    expect(parseId('1000 (deploy)')).toBe(1000);
    expect(parseId(' 33 ')).toBe(33);
    expect(parseId('deploy')).toBe(null);
  });
});

describe('job errors', () => {
  it('reads the names a 409 lists', () => {
    const err = new ApiError(409, '2 items are already there.', { code: 'exists', body: { names: ['a', 'b'], count: 2 } });
    expect(existing(err)).toEqual({ names: ['a', 'b'], count: 2 });
    expect(existing(new ApiError(400, 'no', { code: 'into_itself' }))).toBe(null);
  });
});

describe('ways into Files', () => {
  const folders = [{ t: 'host:stacks', name: 'stacks', path: '/srv/stacks' }];
  it('sends a mount to the volume, the host folder holding it, or into the container', () => {
    const ctx = { id: 'abc', running: true, folders };
    expect(mountHref({ Type: 'volume', Name: 'pg_data', Source: '/var/lib/docker/volumes/pg_data/_data', Destination: '/data' }, ctx)).toBe('/files?t=vol%3Apg_data');
    expect(mountHref({ Type: 'bind', Source: '/srv/stacks/media/config', Destination: '/config' }, ctx)).toBe('/files?t=host%3Astacks&path=%2Fmedia%2Fconfig');
    expect(mountHref({ Type: 'bind', Source: '/srv/stacks', Destination: '/s' }, ctx)).toBe('/files?t=host%3Astacks');
    // /srv/stacks-old isn't inside /srv/stacks.
    expect(mountHref({ Type: 'bind', Source: '/srv/stacks-old', Destination: '/old' }, ctx)).toBe('/files?t=ctr%3Aabc&path=%2Fold');
    expect(mountHref({ Type: 'bind', Source: '/etc/app', Destination: '/app' }, { ...ctx, running: false })).toBe(null);
    expect(mountHref({ Type: 'tmpfs', Source: '', Destination: '/tmp' }, ctx)).toBe(null);
  });

  it('builds backup and export addresses', () => {
    expect(backupUrl('local', ['pg_data'])).toBe('/api/hosts/local/volumes/pg_data/backup');
    expect(backupUrl('local', ['a', 'b c'])).toBe('/api/hosts/local/volumes/backup?name=a&name=b+c');
    expect(exportUrl('local', 'abc')).toBe('/api/hosts/local/docker/containers/abc/export');
  });
});
