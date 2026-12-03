import { describe, expect, it } from 'vitest';
import { byNetworkOrder, CIDR4, inSubnet, IPV4, networkMembers, networkOrigin, type Network } from './networks';

const net = (Name: string, extra: Partial<Network> = {}): Network => ({ Id: 'id-' + Name, Name, Scope: 'local', Driver: 'bridge', ...extra });

describe('networks', () => {
  const nets = [net('proxy', { Labels: { 'docklet.created': 'true' } }), net('cloud_default', { Labels: { 'com.docker.compose.project': 'cloud' } }), net('bridge'), net('old', { Created: '2026-08-02T10:00:00Z' })];
  const members = networkMembers(
    [
      { Id: 'a', Names: ['/grafana'], State: 'running', Labels: { 'com.docker.compose.project': 'monitoring' }, NetworkSettings: { Networks: { proxy: { IPAddress: '172.20.0.9', NetworkID: 'id-proxy' } } } },
      { Id: 'b', Names: ['/nextcloud'], State: 'exited', Labels: { 'com.docker.compose.project': 'cloud' }, NetworkSettings: { Networks: { proxy: { IPAddress: '172.20.0.7' }, cloud_default: { IPAddress: '' } } } },
    ],
    nets,
  );

  it('maps containers to networks, by ID or by name', () => {
    expect(members.get('id-proxy')!.map((m) => [m.name, m.running, m.ip])).toEqual([
      ['grafana', true, '172.20.0.9'],
      ['nextcloud', false, ''],
    ]);
    expect(members.get('id-cloud_default')!.length).toBe(1);
  });

  it('says where a network came from', () => {
    const now = new Date(2026, 11, 3);
    expect(networkOrigin(nets[0], members.get('id-proxy')!, now)).toBe('Created in Docklet · external in 2 projects');
    expect(networkOrigin(nets[1], [], now)).toBe('Compose project · cloud');
    expect(networkOrigin(nets[2], [], now)).toBe('Docker default');
    expect(networkOrigin(nets[3], [], now)).toBe('Created 2 Aug');
  });

  it('puts built-ins last', () => {
    const order = [net('none'), net('zeta'), net('bridge'), net('host'), net('alpha')].sort(byNetworkOrder).map((n) => n.Name);
    expect(order).toEqual(['alpha', 'zeta', 'bridge', 'host', 'none']);
  });

  it('checks addresses', () => {
    expect(CIDR4.test('172.23.0.0/16')).toBe(true);
    expect(CIDR4.test('172.23.0.0')).toBe(false);
    expect(IPV4.test('256.1.1.1')).toBe(false);
    expect(inSubnet('172.23.0.1', '172.23.0.0/16')).toBe(true);
    expect(inSubnet('172.24.0.1', '172.23.0.0/16')).toBe(false);
    expect(inSubnet('10.0.0.1', '0.0.0.0/0')).toBe(true);
  });
});
