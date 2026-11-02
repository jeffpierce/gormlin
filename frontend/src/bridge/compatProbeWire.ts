/**
 * The probe block of gormlin.provider.account.update.v1 (action probe).
 * Mirrors internal/seam CompatProbeReport. No value imports (node tests load it
 * directly). A field the probe could not observe is unknown, never guessed.
 */
export type CompatDialectName = 'model_listing' | 'tool_calling' | 'stream_usage' | 'reasoning_field' | 'token_limit_param' | 'require_parameters';
export type CompatDialectState = 'declared' | 'observed' | 'unknown';
export const COMPAT_DIALECT_NAMES: readonly CompatDialectName[] = ['model_listing', 'tool_calling', 'stream_usage', 'reasoning_field', 'token_limit_param', 'require_parameters'];
const STATES: readonly string[] = ['declared', 'observed', 'unknown'];

export interface CompatProbeStep { readonly name: string; readonly ok: boolean; readonly cause?: string; readonly duration_ms: number }
export interface CompatDialectView { readonly name: CompatDialectName; readonly state: CompatDialectState; readonly value?: string; readonly previous?: string }
export interface CompatAccountState {
  readonly limit_remaining?: number; readonly usage_daily?: number; readonly usage_weekly?: number; readonly usage_monthly?: number;
  readonly is_free_tier?: boolean; readonly observed_at: string;
}
export interface CompatProbeReport {
  readonly host: string; readonly model: string; readonly model_count: number;
  readonly steps: readonly CompatProbeStep[]; readonly dialect: readonly CompatDialectView[]; readonly account?: CompatAccountState;
}

const bad = (): never => { throw new Error('The host returned a probe result Gormlin cannot read. Refresh to see the current state.'); };
const obj = (v: unknown): Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : bad();
const str = (v: unknown, max = 512): string => typeof v === 'string' && v.length <= max ? v : bad();
const num = (v: unknown): number => typeof v === 'number' && Number.isFinite(v) ? v : bad();
const optNum = (v: unknown): number | undefined => v === undefined || v === null ? undefined : num(v);

export function parseCompatDialect(list: unknown): readonly CompatDialectView[] {
  if (!Array.isArray(list)) return bad();
  return list.map((item): CompatDialectView => {
    const d = obj(item);
    const name = d.name as CompatDialectName, state = d.state;
    if (!COMPAT_DIALECT_NAMES.includes(name) || !STATES.includes(state as string)) return bad();
    return { name, state: state as CompatDialectState, ...(typeof d.value === 'string' && d.value ? { value: str(d.value, 128) } : {}),
      ...(typeof d.previous === 'string' && d.previous ? { previous: str(d.previous, 160) } : {}) };
  });
}

/** The topology route's optional compat object: non-secret registration facts plus the stored dialect. */
export interface CompatRouteView {
  readonly display_name: string; readonly host_kind: string; readonly base_url: string; readonly price_source: string;
  readonly dialect: readonly CompatDialectView[];
}
export function parseCompatRouteView(value: unknown): CompatRouteView | undefined {
  if (value === undefined || value === null) return undefined;
  const x = obj(value);
  return { display_name: str(x.display_name, 256), host_kind: str(x.host_kind, 64), base_url: str(x.base_url, 512),
    price_source: str(x.price_source, 32), dialect: parseCompatDialect(x.dialect) };
}

export function parseCompatProbe(value: unknown): CompatProbeReport {
  const x = obj(value);
  if (!Array.isArray(x.steps) || !Array.isArray(x.dialect)) return bad();
  const steps = x.steps.map((item): CompatProbeStep => {
    const s = obj(item);
    if (typeof s.ok !== 'boolean') return bad();
    return { name: str(s.name, 64), ok: s.ok, ...(typeof s.cause === 'string' && s.cause ? { cause: str(s.cause, 512) } : {}), duration_ms: num(s.duration_ms) };
  });
  const dialect = parseCompatDialect(x.dialect);
  let account: CompatAccountState | undefined;
  if (x.account !== undefined && x.account !== null) {
    const a = obj(x.account);
    const fields = { limit_remaining: optNum(a.limit_remaining), usage_daily: optNum(a.usage_daily), usage_weekly: optNum(a.usage_weekly), usage_monthly: optNum(a.usage_monthly) };
    account = { ...Object.fromEntries(Object.entries(fields).filter(([, n]) => n !== undefined)),
      ...(typeof a.is_free_tier === 'boolean' ? { is_free_tier: a.is_free_tier } : {}), observed_at: str(a.observed_at, 64) };
  }
  return { host: str(x.host, 256), model: str(x.model, 512), model_count: num(x.model_count), steps, dialect, ...(account ? { account } : {}) };
}
