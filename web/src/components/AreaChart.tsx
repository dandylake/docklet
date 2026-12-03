// The Stats tab's area chart: a 300×120 SVG with three grid lines, a filled
// area under the series and an optional dashed limit line.
export interface ChartPoint {
  t: number;
  v: number;
}

export function AreaChart(props: { label: string; points: ChartPoint[]; max: number; color: string; limit?: number; height?: number }) {
  const W = 300;
  const H = 120;
  const pts = props.points;
  const t0 = pts.length ? pts[0].t : 0;
  const t1 = pts.length ? pts[pts.length - 1].t : 1;
  const span = Math.max(10_000, t1 - t0); // stretches across the width from the first samples
  const y = (v: number) => Math.min(H - 1, Math.max(2, H - (v / props.max) * H));
  const line = pts.map((p) => `${(((p.t - t0) / span) * W).toFixed(1)},${y(p.v).toFixed(1)}`).join(' ');
  const lastX = pts.length ? (((t1 - t0) / span) * W).toFixed(1) : '0';
  const limitY = props.limit ? y(props.limit) : null;
  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" width="100%" height={props.height ?? 140} role="img" aria-label={props.label}>
      <path d="M0 30H300M0 60H300M0 90H300" stroke="#1E2025" vector-effect="non-scaling-stroke" />
      {limitY != null ? <path d={`M0 ${limitY}H300`} stroke="#F5A524" stroke-dasharray="4 4" vector-effect="non-scaling-stroke" /> : null}
      {pts.length > 1 ? (
        <>
          <polygon points={`0,${H} ${line} ${lastX},${H}`} fill={props.color} fill-opacity="0.10" />
          <polyline points={line} fill="none" stroke={props.color} stroke-width="1.6" vector-effect="non-scaling-stroke" stroke-linejoin="round" />
        </>
      ) : null}
    </svg>
  );
}

/** A round axis maximum a bit above the data, at least `floor`. */
export function niceMax(values: number[], floor: number) {
  const m = Math.max(floor, ...values) * 1.25;
  const p = Math.pow(10, Math.floor(Math.log10(m)));
  for (const s of [1, 2, 2.5, 5, 10]) if (s * p >= m) return s * p;
  return 10 * p;
}
