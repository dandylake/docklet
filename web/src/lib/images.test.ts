import { describe, it, expect } from 'vitest';
import { imageRows, layerCommand, parseRef, pullTotals } from './images';

describe('images', () => {
  it('splits references', () => {
    expect(parseRef('nginx')).toEqual({ image: 'nginx', tag: 'latest' });
    expect(parseRef('ghcr.io/owner/app:1.2')).toEqual({ image: 'ghcr.io/owner/app', tag: '1.2' });
    expect(parseRef('localhost:5000/app')).toEqual({ image: 'localhost:5000/app', tag: 'latest' });
    expect(parseRef('alpine@sha256:abc')).toEqual({ image: 'alpine', tag: '', digest: 'sha256:abc' });
  });

  it('cleans history commands', () => {
    expect(layerCommand('/bin/sh -c #(nop)  EXPOSE 80')).toBe('EXPOSE 80');
    expect(layerCommand('/bin/sh -c apt-get update &&   apt-get install -y curl')).toBe('RUN apt-get update && apt-get install -y curl');
    expect(layerCommand('RUN /bin/sh -c npm ci # buildkit')).toBe('RUN npm ci');
    expect(layerCommand('COPY . /app # buildkit')).toBe('COPY . /app');
  });

  it('makes one row per tag and one for an untagged image', () => {
    const rows = imageRows([
      { Id: 'sha256:1', RepoTags: ['postgres:16', 'postgres:latest'], RepoDigests: [], Created: 1, Size: 10, Containers: 0 },
      { Id: 'sha256:2', RepoTags: ['<none>:<none>'], RepoDigests: [], Created: 1, Size: 5, Containers: 0 },
    ]);
    expect(rows.map((r) => r.key)).toEqual(['postgres:16', 'postgres:latest', 'sha256:2']);
    expect(rows[0].otherTags).toEqual(['postgres:latest']);
    expect(rows[2].dangling).toBe(true);
  });

  it('totals layer progress, leaving out layers already on the machine', () => {
    const l = (id: string, status: string, current: number, total: number, done = false) => ({ id, status, current, total, done });
    expect(pullTotals([l('a', 'Downloading', 50, 200), l('b', 'Already exists', 0, 0, true)])).toEqual({ have: 50, total: 200 });
    expect(pullTotals([l('a', 'Pull complete', 50, 200, true)])).toEqual({ have: 200, total: 200 });
    expect(pullTotals(null)).toEqual({ have: 0, total: 0 });
  });
});
