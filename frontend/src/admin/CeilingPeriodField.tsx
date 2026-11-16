import { CEILING_PERIODS } from '../control-plane/ceilingPeriod';

/** The 'Repeats' choice of a ceiling form. A period starts at the UTC start time and repeats until the UTC end; the host counts only the current one. */
export function CeilingPeriodField({ value, onChange, disabled }: { readonly value: string; readonly onChange: (period: string) => void; readonly disabled?: boolean }) {
  return <label className="requestPolicy__field" title="Each period begins at the UTC start time, and the count starts again every period until the UTC end."><span>Repeats</span><select value={value} onChange={(event) => onChange(event.target.value)} disabled={disabled}>
    {CEILING_PERIODS.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
  </select></label>;
}

const utcText = (iso: string): string => { const at = new Date(iso); return Number.isNaN(at.valueOf()) ? iso : `${at.toISOString().slice(0, 19).replace('T', ' ')}`; };

/** The period a refreshed measurement counted, shown beside its figure: the host's answer for a repeating rule. Nothing for a one-off window. */
export function MeasuredPeriod({ summary }: { readonly summary: { readonly period?: string; readonly window_start: string; readonly window_end: string } }) {
  if (!summary.period) return null;
  return <div><dt>This period</dt><dd>{utcText(summary.window_start)} to {utcText(summary.window_end)} UTC</dd></div>;
}

/** The period field of a save or a summary query: omitted for a one-off window, so a rule saved before periods existed is written back unchanged. */
export const periodField = (period: string | undefined): { readonly period?: string } => period ? { period } : {};
