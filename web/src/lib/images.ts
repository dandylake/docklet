// Images: list rows, history cleanup, and starting pulls.
import { hostPath, post } from './api';
import type { Job } from './jobs';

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
// Pulls run as background jobs in the panel (kind "pull"). The job's result carries
// each layer's progress while it runs; see PullState in internal/server/pull_job.go.

export interface PullLayer {
  id: string;
  status: string;
  current: number;
  total: number;
  done: boolean;
}

export interface PullState {
  refs: string[];
  n: number;
  layers: PullLayer[] | null;
  status?: string;
  upToDate?: boolean;
  updated: string[] | null;
  current: string[] | null;
  failed?: { name: string; message: string }[];
}

/** What the image being pulled has downloaded, out of what it needs. Layers already on the machine don't count. */
export function pullTotals(layers: PullLayer[] | null | undefined) {
  let have = 0;
  let total = 0;
  for (const l of layers ?? []) {
    if (l.status === 'Already exists') continue;
    total += l.total;
    have += l.done ? l.total : l.current;
  }
  return { have, total };
}

/** Starts a pull job for one or more images. */
export function startPull(host: string, refs: string[], platform = '') {
  return post<Job>(hostPath(host, 'pull'), { refs, platform });
}
