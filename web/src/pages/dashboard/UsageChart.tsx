// Resource usage: CPU, Memory or Network over 15M, 1H or 24H, from the agent's
// in-memory history. The x axis always spans the whole range, so a short history
// (Docklet restarted recently) fills in from the right.
import { type ChartView, type Metric, type Range, type Series, RANGE_MS, chartView } from '../../lib/dashboard';

export const COLOR: Record<Metric, string> = { cpu: '#4C82FB', memory: '#F5A524', network: '#2EBD85' };
const METRICS: { value: Metric; label: string }[] = [
  { value: 'cpu', label: 'CPU' },
  { value: 'memory', label: 'Memory' },
  { value: 'network', label: 'Network' },
];
const RANGES: { value: Range; label: string }[] = [
  { value: '15m', label: '15M' },
  { value: '1h', label: '1H' },
  { value: '24h', label: '24H' },
];
export const LONG: Record<Range, string> = { '15m': '15 minutes', '1h': 'hour', '24h': '24 hours' };

export function Segs<T extends string>(props: { label: string; value: T; options: { value: T; label: string }[]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={props.label} class="segs">
      {props.options.map((o) => (
        <button key={o.value} type="button" aria-pressed={o.value === props.value} onClick={() => props.onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

const W = 600;
const H = 220;

/**
 * The series' points in a W×H box: the line, and the area under it (empty under two
 * points). The x axis spans the whole range, ending at the newest sample.
 */
export function plot(v: ChartView, series: Series | undefined, range: Range, w: number, h: number) {
  const span = RANGE_MS[range];
  const end = series?.now?.t ?? Date.now();
  const x = (t: number) => Math.max(0, ((t - (end - span)) / span) * w);
  const y = (val: number) => Math.min(h - 1, Math.max(1, h - (val / v.max) * h));
  const pts = v.values.filter((p) => p.t > end - span);
  const line = pts.map((p) => `${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(' ');
  const area = pts.length > 1 ? `${x(pts[0].t).toFixed(1)},${h} ${line} ${x(pts[pts.length - 1].t).toFixed(1)},${h}` : '';
  return { n: pts.length, line, area };
}

export function UsageChart(props: { series: Series | undefined; error?: string; metric: Metric; range: Range; onMetric: (m: Metric) => void; onRange: (r: Range) => void }) {
  const v = chartView(props.series, props.metric);
  const { n, line, area } = plot(v, props.series, props.range, W, H);
  const color = COLOR[props.metric];
  const missing = props.error ?? v.missing;
  return (
    <section class="dpanel usage" aria-label="Resource usage">
      <div class="dhead">
        <Segs label="Metric" value={props.metric} options={METRICS} onChange={props.onMetric} />
        <Segs label="Range" value={props.range} options={RANGES} onChange={props.onRange} />
      </div>
      <div class="ustats">
        <span class="unow">{v.now}</span>
        <span class="ucap">{v.caption}</span>
        <span class="uavg">{v.stats}</span>
        <span class="unote">History kept in memory · resets when Docklet restarts</span>
      </div>
      <div class="uchart">
        <div class="uplot">
          <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`${METRICS.find((m) => m.value === props.metric)!.label} usage over the last ${LONG[props.range]}`}>
            <path d={`M0 ${H * 0.25}H${W}M0 ${H * 0.5}H${W}M0 ${H * 0.75}H${W}`} stroke="#1E2025" vector-effect="non-scaling-stroke" />
            {n > 1 ? (
              <>
                <polygon points={area} fill={color} fill-opacity="0.12" />
                <polyline points={line} fill="none" stroke={color} stroke-width="1.8" vector-effect="non-scaling-stroke" stroke-linejoin="round" />
              </>
            ) : null}
          </svg>
          {missing ? <p class="umissing">{missing}</p> : n < 2 ? <p class="umissing">Collecting the first samples…</p> : null}
        </div>
        <div class="uaxis" aria-hidden="true">
          {v.axis.map((a, i) => (
            <span key={i}>{a}</span>
          ))}
        </div>
      </div>
    </section>
  );
}
