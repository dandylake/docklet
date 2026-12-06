import { describe, expect, it } from 'vitest';
import { isLoopback, joinCommand, nameProblem } from './hosts';

describe('join command', () => {
  it('mounts what was ticked, keeps the credential, and names the host', () => {
    const cmd = joinCommand({
      image: 'ghcr.io/dandylake/docklet:1.0.0',
      panel: 'https://docklet.example.com',
      name: 'nas-02',
      token: 'djt_9fK2mQx7Lr4vB8nZ',
      mounts: new Set(['volumes', 'srv']),
    });
    expect(cmd).toBe(
      [
        'docker run -d --name docklet-agent --restart unless-stopped',
        '  -v /var/run/docker.sock:/var/run/docker.sock',
        '  -v /var/lib/docker/volumes:/var/lib/docker/volumes',
        '  -v /srv:/srv',
        '  -v docklet-agent:/state',
        '  ghcr.io/dandylake/docklet:1.0.0 agent --panel https://docklet.example.com',
        '  --name nas-02 --token djt_9fK2mQx7Lr4vB8nZ',
      ].join(' \\\n'),
    );
  });

  it('always mounts the socket, and adds machine figures read-only', () => {
    const cmd = joinCommand({ image: 'i', panel: 'http://p', name: '', token: 't', mounts: new Set(['machine']) });
    expect(cmd).toContain('-v /var/run/docker.sock:/var/run/docker.sock');
    expect(cmd).toContain('-v /proc:/host/proc:ro \\\n  -v /var/lib/docker:/host/docker-root:ro');
    expect(cmd).not.toContain('/srv');
    expect(cmd).not.toMatch(/--name (?!docklet-agent)/);
    expect(cmd.endsWith('--token t')).toBe(true);
  });
});

describe('host names', () => {
  it('follow the panel rules', () => {
    expect(nameProblem('nas-02', ['homelab-01'])).toBeNull();
    expect(nameProblem('', [])).toBe('Give the host a name.');
    expect(nameProblem('a b', [])).toMatch(/letters, digits/);
    expect(nameProblem('Homelab-01', ['homelab-01'])).toBe("There's already a host called Homelab-01.");
  });
});

describe('loopback panel addresses', () => {
  it('are the ones another machine cannot reach', () => {
    for (const u of ['http://localhost:9000', 'http://127.0.0.1:5173', 'http://[::1]:9000', 'http://app.localhost']) expect(isLoopback(u)).toBe(true);
    for (const u of ['http://192.168.1.10:9000', 'https://docklet.example.com']) expect(isLoopback(u)).toBe(false);
  });
});
