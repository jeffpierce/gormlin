import { useId, type ReactElement } from 'react';
import type { UsageHistoryDay } from '../bridge/generated/usage.gen';
import { chartSummary, compactNumber, dayCost, dayCostLabel, fullNumber, niceMax } from './usageHistoryMath';
import { formatMoneyTick } from './usageMoney';

const W = 960; const H = 240; const LEFT = 68; const RIGHT = 12; const TOP = 14; const BOTTOM = 32;
const PLOT_W = W - LEFT - RIGHT; const PLOT_H = H - TOP - BOTTOM;
const TICKS = 4;

interface ChartProps { readonly points: readonly UsageHistoryDay[]; readonly currency: string; readonly kind: 'tokens' | 'cost' }

function Axes({ max, format, points }: { readonly max: number; readonly format: (v: number) => string; readonly points: readonly UsageHistoryDay[] }): ReactElement {
  const labelEvery = points.length > 31 ? 15 : 7;
  return <g className="usageHistory__axes">
    {Array.from({ length: TICKS + 1 }, (_, i) => {
      const y = TOP + PLOT_H - (PLOT_H * i) / TICKS;
      return <g key={i}><line className="usageHistory__grid" x1={LEFT} x2={W - RIGHT} y1={y} y2={y} />
        <text className="usageHistory__tick" x={LEFT - 6} y={y + 4} textAnchor="end">{format((max * i) / TICKS)}</text></g>;
    })}
    {points.map((p, i) => ((i % labelEvery === 0 && points.length - 1 - i >= labelEvery / 2) || i === points.length - 1)
      ? <text key={p.date} className="usageHistory__tick" x={LEFT + (PLOT_W * (i + 0.5)) / points.length} y={H - 10} textAnchor={i === 0 ? 'start' : i === points.length - 1 ? 'end' : 'middle'}>{p.date.slice(5)}</text>
      : null)}
  </g>;
}

export function UsageHistoryChart({ points, currency, kind }: ChartProps): ReactElement {
  const id = useId();
  const slot = PLOT_W / points.length;
  const barW = Math.max(1.5, slot * 0.7);
  const x = (i: number): number => LEFT + slot * i + (slot - barW) / 2;
  const title = kind === 'tokens' ? 'Daily input and output tokens' : `Daily estimated cost in ${currency}`;
  const tokenMax = niceMax(Math.max(0, ...points.map((p) => p.input_tokens + p.output_tokens)));
  const costMax = niceMax(Math.max(0, ...points.map((p) => dayCost(p, currency) ?? 0)));
  const max = kind === 'tokens' ? tokenMax : costMax;
  const y = (v: number): number => TOP + PLOT_H - (PLOT_H * v) / max;
  const costPaths: string[] = []; let activePath = '';
  points.forEach((p, i) => { const value = dayCost(p, currency); if (value === null) { if (activePath) costPaths.push(activePath); activePath = ''; return; } activePath += `${activePath ? ' L' : 'M'}${(LEFT + slot * (i + 0.5)).toFixed(1)} ${y(value).toFixed(1)}`; });
  if (activePath) costPaths.push(activePath);
  return <figure className="usageHistory__figure">
    <figcaption id={`${id}-t`}>{title}</figcaption>
    <svg className="usageHistory__svg" viewBox={`0 0 ${W} ${H}`} role="img" aria-labelledby={`${id}-t ${id}-d`} preserveAspectRatio="xMidYMid meet">
      <desc id={`${id}-d`}>{chartSummary(points, currency)}</desc>
      <Axes max={max} format={kind === 'tokens' ? compactNumber : (v) => formatMoneyTick(v, max, currency)} points={points} />
      {kind === 'tokens' ? points.map((p, i) => {
        const inH = (PLOT_H * p.input_tokens) / max; const outH = (PLOT_H * p.output_tokens) / max;
        return <g key={p.date} className="usageHistory__day"><title>{`${p.date}: ${fullNumber(p.input_tokens)} observed input${p.missing_input_requests ? `, ${p.missing_input_requests} missing` : ''}, ${fullNumber(p.output_tokens)} observed output${p.missing_output_requests ? `, ${p.missing_output_requests} missing` : ''} tokens, ${p.requests} requests${!p.coverage_complete ? ', range coverage uncertain' : ''}`}</title>
          <rect className="usageHistory__hit" x={LEFT + slot * i} y={TOP} width={slot} height={PLOT_H} />
          <rect className="usageHistory__input" x={x(i)} y={TOP + PLOT_H - inH} width={barW} height={inH} />
          <rect className="usageHistory__output" x={x(i)} y={TOP + PLOT_H - inH - outH} width={barW} height={outH} /></g>;
      }) : <>
        {costPaths.map((d, i) => <path key={i} className="usageHistory__costLine" d={d} fill="none" />)}
        {points.map((p, i) => { const value = dayCost(p, currency); return <g key={p.date} className="usageHistory__day"><title>{`${p.date}: ${dayCostLabel(p, currency)}${p.unpriced_cost_requests ? `, ${p.unpriced_cost_requests} unpriced` : ''}${!p.coverage_complete ? ', range coverage uncertain' : ''}`}</title>
          <rect className="usageHistory__hit" x={LEFT + slot * i} y={TOP} width={slot} height={PLOT_H} />
          {value !== null ? <circle className="usageHistory__costDot" cx={LEFT + slot * (i + 0.5)} cy={y(value)} r={points.length > 31 ? 2 : 3} /> : null}</g>; })}
      </>}
    </svg>
  </figure>;
}

export function HistoryLegend({ currency }: { readonly currency: string }): ReactElement {
  return <ul className="usageHistory__legend" aria-label="Chart legend">
    <li><svg width="14" height="14" aria-hidden="true"><rect className="usageHistory__input" width="14" height="14" rx="2" /></svg>Input tokens</li>
    <li><svg width="14" height="14" aria-hidden="true"><rect className="usageHistory__output" width="14" height="14" rx="2" /></svg>Output tokens</li>
    {currency ? <li><svg width="22" height="14" aria-hidden="true"><path className="usageHistory__costLine" d="M0 12 L11 3 L22 12" fill="none" /><circle className="usageHistory__costDot" cx="11" cy="3" r="3" /></svg>Estimated cost ({currency})</li> : null}
  </ul>;
}
