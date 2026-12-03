import { describe, expect, it } from 'vitest';
import { displayName, parsePairs, volumeMounts, volumeOrigin, VOLUME_NAME, type Volume } from './volumes';

const vol = (Name: string, Labels: Record<string, string> | null = null): Volume => ({ Name, Labels, Driver: 'local', Mountpoint: '', Scope: 'local', Options: null });

describe('volumes', () => {
  it('names where a volume comes from', () => {
    expect(volumeOrigin(vol('pg_data', { 'com.docker.compose.project': 'cloud' }))).toBe('Compose project · cloud');
    expect(volumeOrigin(vol('old_cache'))).toBe('Standalone');
    const anon = vol('3f9e2c71b0a8d5e4' + '0'.repeat(48));
    expect(volumeOrigin(anon)).toBe('Anonymous volume');
    expect(displayName(anon)).toBe('3f9e2c71b0a8…');
  });

  it('maps mounts to volumes', () => {
    const m = volumeMounts([
      { Id: 'b', Names: ['/web'], State: 'exited', Mounts: [{ Type: 'volume', Name: 'data', Destination: '/srv', RW: false }] },
      { Id: 'a', Names: ['/app'], State: 'running', Mounts: [{ Type: 'volume', Name: 'data', Destination: '/data', RW: true }, { Type: 'bind', Source: '/etc', Destination: '/etc', RW: true }] },
    ]);
    expect(m.get('data')).toEqual([
      { container: 'app', running: true, path: '/data', rw: true },
      { container: 'web', running: false, path: '/srv', rw: false },
    ]);
    expect(m.size).toBe(1);
  });

  it('parses key=value lines', () => {
    expect(parsePairs('type=none\n\n o=bind \ndevice=/mnt/a=b', 'Driver options')).toEqual({ type: 'none', o: 'bind', device: '/mnt/a=b' });
    expect(() => parsePairs('ok=1\nnope', 'Labels')).toThrow('Labels, line 2: use key=value.');
  });

  it('checks names like Docker', () => {
    expect(VOLUME_NAME.test('jellyfin_cache')).toBe(true);
    expect(VOLUME_NAME.test('a')).toBe(false);
    expect(VOLUME_NAME.test('-x')).toBe(false);
    expect(VOLUME_NAME.test('a b')).toBe(false);
  });
});
