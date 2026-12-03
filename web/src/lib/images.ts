// Images: list rows, history cleanup, and pulls that outlive their dialog.
import { signal, type Signal } from '@preact/signals';
import { dockerPath, ndjson, request } from './api';

export interface ImageSummary {
  Id: string;
  RepoTags: string[] | null;
  RepoDigests: string[] | null;
  Created: number;
  Size: number;
  Containers: number;
}

/** One row per tag, like `docker images`; untagged images get one dangling row. */
export interface ImageRow {
  key: string; // repo:tag, or the ID for a dangling image
  id: string;
  repo: string; // '<none>' when dangling
  tag: string;
  size: number;
  created: number;
  dangling: boolean;
  otherTags: string[];
}

export function imageRows(list: ImageSummary[]): ImageRow[] {
  const rows: ImageRow[] = [];
  for (const im of list) {
    const tags = (im.RepoTags ?? []).filter((t) => t !== '<none>:<none>');
    if (!tags.length) {
      rows.push({ key: im.Id, id: im.Id, repo: '<none>', tag: '', size: im.Size, created: im.Created, dangling: true, otherTags: [] });
      continue;
    }
    for (const t of tags) {
      const i = t.lastIndexOf(':');
      rows.push({ key: t, id: im.Id, repo: t.slice(0, i), tag: t.slice(i + 1), size: im.Size, created: im.Created, dangling: false, otherTags: tags.filter((x) => x !== t) });
    }
  }
  return rows;
}

/** "/bin/sh -c #(nop)  EXPOSE 80" → "EXPOSE 80"; "/bin/sh -c apt-get …" → "RUN apt-get …". */
export function layerCommand(createdBy: string) {
  let s = (createdBy || '').trim();
  s = s.replace(/\s*# buildkit$/, '');
  const nop = s.match(/^\/bin\/sh -c #\(nop\)\s+(.*)$/s);
  if (nop) return nop[1].trim().replace(/\s+/g, ' ');
  const sh = s.match(/^\/bin\/sh -c\s+(.*)$/s);
  if (sh) return 'RUN ' + sh[1].trim().replace(/\s+/g, ' ');
  if (/^RUN \/bin\/sh -c /.test(s)) return 'RUN ' + s.slice('RUN /bin/sh -c '.length).replace(/\s+/g, ' ');
  return s.replace(/\s+/g, ' ') || '—';
}

/** Splits "ghcr.io/owner/app:1.2" or "nginx" into image and tag (default latest). */
export function parseRef(ref: string): { image: string; tag: string; digest?: string } {
  const r = ref.trim();
  const at = r.indexOf('@');
  if (at > 0) return { image: r.slice(0, at), tag: '', digest: r.slice(at + 1) };
  const colon = r.lastIndexOf(':');
  if (colon > r.lastIndexOf('/')) return { image: r.slice(0, colon), tag: r.slice(colon + 1) || 'latest' };
  return { image: r, tag: 'latest' };
}

export function refName(ref: string) {
  const p = parseRef(ref);
  return p.digest ? `${p.image}@${p.digest}` : `${p.image}:${p.tag}`;
}

// ---- pulls ----

export interface PullLayer {
  id: string;
  status: string;
  current: number;
  total: number;
  done: boolean;
}

export interface Pull {
  ref: string;
  host: string;
  layers: PullLayer[];
  state: 'running' | 'done' | 'error' | 'cancelled';
  message?: string; // Docker's last status line, or the error
  upToDate?: boolean;
  startedAt: number;
  endedAt?: number;
  abort: AbortController;
}

const DONE = /^(Pull complete|Already exists|Download complete)$/;

/** Applies one line of Docker's pull progress. */
export function applyProgress(p: Pull, m: { status?: string; id?: string; progressDetail?: { current?: number; total?: number }; error?: string; errorDetail?: { message?: string } }): Pull {
  if (m.error || m.errorDetail?.message) return { ...p, state: 'error', message: m.errorDetail?.message ?? m.error };
  const status = m.status ?? '';
  if (/^Status: Image is up to date/.test(status)) return { ...p, upToDate: true, message: status.replace(/^Status: /, '') };
  if (/^Status: /.test(status) || /^Digest: /.test(status)) return { ...p, message: status.replace(/^Status: /, '') };
  // Layer lines have a 12-character hex id; the first "Pulling from x" line uses the tag as its id.
  if (!m.id || !/^[0-9a-f]{12}$/.test(m.id)) return { ...p, message: status || p.message };
  const layers = p.layers.slice();
  let i = layers.findIndex((l) => l.id === m.id);
  if (i < 0) {
    layers.push({ id: m.id, status, current: 0, total: 0, done: false });
    i = layers.length - 1;
  }
  const l = { ...layers[i], status };
  if (status === 'Downloading' && m.progressDetail?.total) {
    l.current = m.progressDetail.current ?? 0;
    l.total = m.progressDetail.total;
  }
  if (status === 'Download complete' && l.total) l.current = l.total;
  if (DONE.test(status)) l.done = status !== 'Download complete';
  layers[i] = l;
  return { ...p, layers };
}

export function pullTotals(p: Pull) {
  let have = 0;
  let total = 0;
  for (const l of p.layers) {
    if (l.status === 'Already exists') continue;
    total += l.total;
    have += l.done ? l.total : l.current;
  }
  return { have, total };
}

/** Starts a pull. The returned signal updates as Docker reports progress. */
export function startPull(host: string, ref: string, platform: string): Signal<Pull> {
  const { image, tag, digest } = parseRef(ref);
  const s = signal<Pull>({ ref: refName(ref), host, layers: [], state: 'running', startedAt: Date.now(), abort: new AbortController() });
  const q = new URLSearchParams({ fromImage: digest ? `${image}@${digest}` : image });
  if (!digest) q.set('tag', tag);
  if (platform) q.set('platform', platform);
  (async () => {
    try {
      const res = await request('POST', dockerPath(host, `images/create?${q}`), undefined, { signal: s.value.abort.signal });
      await ndjson(res, (m) => {
        s.value = applyProgress(s.value, m);
      });
      if (s.value.state === 'running') s.value = { ...s.value, state: 'done', endedAt: Date.now() };
    } catch (e) {
      const err = e as Error;
      s.value = { ...s.value, state: err.name === 'AbortError' ? 'cancelled' : 'error', message: err.name === 'AbortError' ? 'Cancelled' : err.message, endedAt: Date.now() };
    }
  })();
  return s;
}
