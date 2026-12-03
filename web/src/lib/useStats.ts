// One container's live samples from stats/{host}/{id}, kept for up to an hour
// while the page is open (plan decision 7: charts fill "since opened").
import { useEffect, useState } from 'preact/hooks';
import { live } from './stream';

export interface Sample {
  cpu: number;
  mem: number;
  memLimit: number;
  netRx: number;
  netTx: number;
  blkRead: number;
  blkWrite: number;
}
export interface Point {
  t: number;
  s: Sample;
}

const KEEP_MS = 60 * 60 * 1000;

export function useStats(host: string, id: string | undefined, running: boolean) {
  const [points, setPoints] = useState<Point[]>([]);
  useEffect(() => {
    if (!id || !running) return;
    return live.subscribe(`stats/${host}/${id}`, (m) => {
      if (m.type !== 'sample') return;
      const p = m.data as Point;
      setPoints((prev) => {
        const cut = p.t - KEEP_MS;
        const kept = prev.length && prev[0].t < cut ? prev.filter((x) => x.t >= cut) : prev;
        return [...kept, p];
      });
    });
  }, [host, id, running]);
  return points;
}

/** Bytes per second between consecutive samples of a cumulative counter. */
export function rates(points: Point[], key: 'netRx' | 'netTx') {
  const out: { t: number; v: number }[] = [];
  for (let i = 1; i < points.length; i++) {
    const dt = (points[i].t - points[i - 1].t) / 1000;
    const d = points[i].s[key] - points[i - 1].s[key];
    if (dt > 0) out.push({ t: points[i].t, v: Math.max(0, d / dt) });
  }
  return out;
}
