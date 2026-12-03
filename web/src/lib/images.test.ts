import { describe, it, expect } from 'vitest';
import { applyProgress, imageRows, layerCommand, parseRef, pullTotals, type Pull } from './images';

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

  it('tracks layer progress', () => {
    let p: Pull = { ref: 'x:1', host: 'local', layers: [], state: 'running', startedAt: 0, abort: new AbortController() };
    p = applyProgress(p, { status: 'Pulling from library/x', id: '1' });
    p = applyProgress(p, { status: 'Pulling fs layer', id: 'aaaaaaaaaaaa' });
    p = applyProgress(p, { status: 'Already exists', id: 'bbbbbbbbbbbb' });
    p = applyProgress(p, { status: 'Downloading', id: 'aaaaaaaaaaaa', progressDetail: { current: 50, total: 200 } });
    expect(p.layers.length).toBe(2);
    expect(pullTotals(p)).toEqual({ have: 50, total: 200 });
    p = applyProgress(p, { status: 'Pull complete', id: 'aaaaaaaaaaaa' });
    expect(pullTotals(p)).toEqual({ have: 200, total: 200 });
    p = applyProgress(p, { error: 'manifest unknown', errorDetail: { message: 'manifest unknown' } });
    expect(p.state).toBe('error');
  });
});
