import { describe, expect, it } from 'vitest';
import { type ImageUpdate, groupByProject, toLabel, fromLabel, updateSteps, versionPair, updateWarning, whyNotChecked } from './updates';

const u = (o: Partial<ImageUpdate>): ImageUpdate => ({ container: 'c', id: 'x', image: 'a:1', kind: 'build', to: 'a:1', toTag: '1', current: '1', available: '1', health: false, ...o });

describe('image updates', () => {
  it('groups by project, most updates first, Standalone last', () => {
    const g = groupByProject([u({ container: 'ha' }), u({ container: 'traefik', project: 'edge' }), u({ container: 'a', project: 'monitoring' }), u({ container: 'b', project: 'monitoring' })]);
    expect(g.map((x) => x.project)).toEqual(['monitoring', 'edge', '']);
  });

  it('shows digests for new builds only', () => {
    const b = u({ current: '29.0.8', available: '29.0.9', currentDigest: 'sha256:a1f3c29e00', availableDigest: 'sha256:7d2e91b0ff' });
    expect([fromLabel(b), toLabel(b)]).toEqual(['29.0.8 · a1f3c29e', '29.0.9 · 7d2e91b0']);
    expect(fromLabel({ ...b, kind: 'version' })).toBe('29.0.8');
  });

  it('pairs versions on a phone, and digests when a build reads the same on both sides', () => {
    const dig = { currentDigest: 'sha256:a1f3c29e00', availableDigest: 'sha256:7d2e91b0ff' };
    expect(versionPair(u({ current: '16.4', available: '16.6', ...dig }))).toEqual(['16.4', '16.6']);
    expect(versionPair(u({ current: 'java17', available: 'java17', ...dig }))).toEqual(['java17 · a1f3c29e', '7d2e91b0']);
    expect(versionPair(u({ kind: 'version', current: '1', available: '1', ...dig }))).toEqual(['1', '1']);
  });

  it('lists what an update does', () => {
    const g = u({ container: 'grafana', image: 'grafana/grafana:11.2', kind: 'version', toTag: '11.3.1', project: 'monitoring', file: '/s/monitoring/compose.yaml', diff: { file: 'monitoring/compose.yaml', line: 4, old: 'a', new: 'b' } });
    expect(updateSteps(g).map((s) => s.text)).toEqual([
      'Pull grafana/grafana:11.3.1',
      'Change the image line in compose.yaml',
      'Recreate grafana (project monitoring)',
      'Check it’s still running after 10 s',
      'Keep grafana/grafana:11.2 7 days for Roll back',
    ]);
    expect(updateSteps({ ...g, health: true })[3].text).toBe('Wait until Docker reports it healthy');
    expect(updateWarning(u({ container: 'postgres', db: 'postgres' }), '/srv/backups')).toBe('Database: Docklet saves a dump to /srv/backups/postgres first.');
  });

  it('says why an image was not checked', () => {
    expect(whyNotChecked({ container: 'm', id: '', image: '', reason: 'pinned' })).toBe('Pinned by digest, never checked');
    expect(whyNotChecked({ container: 'caddy', id: '', image: '', reason: 'docklet' })).toBe('Part of Docklet: update it on the host with docker compose pull');
    expect(whyNotChecked({ container: 'docklet', id: '', image: '', reason: 'docklet', detail: 'self' })).toBe('Docklet itself: use Update Docklet in Settings › General');
    expect(whyNotChecked({ container: 'p', id: '', image: '', reason: 'skipped', skippedTo: '2024.10', skippedAt: Date.now() })).toBe('Skipped 2024.10 today');
  });
});
