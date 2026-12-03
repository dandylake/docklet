// CPU, memory and network charts from the samples collected since the page opened.
import { bytes, memPair, pct, rate } from '../../lib/format';
import { type Point, rates } from '../../lib/useStats';
import { AreaChart, niceMax } from '../../components/AreaChart';

export function StatsTab(props: { points: Point[]; running: boolean; name: string; memLimit: number }) {
  const pts = props.points;
  if (!props.running && !pts.length) return <div class="stats-note">Stats appear while {props.name} is running.</div>;
  if (!pts.length) return <div class="stats-note">Collecting the first samples…</div>;
  const last = pts[pts.length - 1].s;
  const cpu = pts.map((p) => ({ t: p.t, v: p.s.cpu }));
  const mem = pts.map((p) => ({ t: p.t, v: p.s.mem }));
  const rx = rates(pts, 'netRx');
  const tx = rates(pts, 'netTx');
  const limit = props.memLimit;
  const memMax = limit ? limit / 0.8 : niceMax(mem.map((p) => p.v), 64 * 1024 * 1024);
  const since = 'since opened';
  const charts = [
    { label: 'CPU', now: pct(last.cpu), color: '#4C82FB', points: cpu, max: niceMax(cpu.map((p) => p.v), 1), note: `Share of the whole machine · ${since}` },
    {
      label: 'Memory',
      now: limit ? memPair(last.mem, limit) : bytes(last.mem),
      color: '#F5A524',
      points: mem,
      max: memMax,
      limit: limit || undefined,
      note: limit ? `Dashed line is the ${bytes(limit)} limit · ${since}` : `No memory limit set · ${since}`,
    },
    { label: 'Network in', now: rate(rx.length ? rx[rx.length - 1].v : 0), color: '#2EBD85', points: rx, max: niceMax(rx.map((p) => p.v), 1024), note: 'Received' },
    { label: 'Network out', now: rate(tx.length ? tx[tx.length - 1].v : 0), color: '#A9C3FF', points: tx, max: niceMax(tx.map((p) => p.v), 1024), note: 'Sent' },
  ];
  return (
    <div class="charts">
      {charts.map((c) => (
        <div class="chart" key={c.label}>
          <span class="h">
            {c.label}
            <span>{c.now}</span>
          </span>
          <AreaChart label={`${c.label} ${since}`} points={c.points} max={c.max} color={c.color} limit={c.limit} />
          <span class="n">{c.note}</span>
        </div>
      ))}
    </div>
  );
}
