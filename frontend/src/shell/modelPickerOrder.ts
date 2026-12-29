/** Deterministic ordering and filtering for the composer model picker. Pure: no React, no storage. */
import type { PricingPeakHours } from '../bridge/generated/common.gen';

export const MODEL_PICKER_ORDER_RULE = 'Auto first, then pinned, then recently used, then A-Z by vendor with the newest releases first.';

export interface PickerPrice { readonly input_per_million: string; readonly output_per_million: string; readonly not_applied?: Readonly<Record<string, string>>; readonly weekday_peak_hours?: readonly PricingPeakHours[] }
export interface PickerModel {
  readonly key: string;
  readonly accountId: string;
  /** The account's vendor label; names the vendor group of ids without a '/'. */
  readonly shortname: string;
  readonly modelId: string;
  readonly label: string;
  readonly releasedAt?: string;
  readonly createdAt?: string;
  readonly inputTokenLimit?: number;
  readonly listedPrice?: PickerPrice;
  readonly capabilities?: {
    readonly tool_calling?: boolean;
    readonly reasoning?: boolean;
    readonly input_modalities?: readonly string[];
  };
}
export interface PickerFilters {
  readonly toolCalling: boolean;
  readonly reasoning: boolean;
  readonly vision: boolean;
  /** Minimum context in tokens; 0 means no minimum. */
  readonly minContext: number;
}
export const DEFAULT_PICKER_FILTERS: PickerFilters = { toolCalling: true, reasoning: false, vision: false, minContext: 0 };
export const MIN_CONTEXT_PRESETS: readonly { readonly value: number; readonly label: string }[] = [
  { value: 0, label: 'Any' }, { value: 32000, label: '32K' }, { value: 128000, label: '128K' },
  { value: 200000, label: '200K' }, { value: 1000000, label: '1M' },
];
/** The chat menu's Auto rows (useAutoRouteOptions), one per account route Auto can run on: always first, never hidden
 * by a capability filter. Each key is "auto" plus its account route. */
export const AUTO_PICKER_KEY = 'auto';
export const autoPickerKey = (route: string) => route ? `${AUTO_PICKER_KEY}:${route}` : AUTO_PICKER_KEY;
export const isAutoPickerKey = (key: string) => key === AUTO_PICKER_KEY || key.startsWith(`${AUTO_PICKER_KEY}:`);
export type PickerTier = 'auto' | 'pinned' | 'recent' | 'rest';
export interface PickerEntry<M extends PickerModel = PickerModel> {
  readonly model: M;
  readonly tier: PickerTier;
  /** Vendor group label, set on every entry (only the rest tier is grouped by it). */
  readonly vendor: string;
}
export interface PickerArrangement<M extends PickerModel = PickerModel> {
  readonly entries: readonly PickerEntry<M>[];
  readonly hiddenByFilters: number;
}
export interface PickerContext {
  readonly pins: ReadonlySet<string>;
  /** Pin key -> last-use time (ms since epoch). */
  readonly recents: ReadonlyMap<string, number>;
  readonly filters: PickerFilters;
  readonly query: string;
}

export const pinKey = (accountId: string, modelId: string): string => JSON.stringify([accountId, modelId]);

const fold = (text: string): string => text.normalize('NFKC').toLowerCase();
const cmp = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

export function vendorOf(model: Pick<PickerModel, 'modelId' | 'shortname'>): string {
  const slash = model.modelId.indexOf('/');
  return slash > 0 ? model.modelId.slice(0, slash) : model.shortname;
}

function releaseTime(model: PickerModel): number | undefined {
  for (const value of [model.releasedAt, model.createdAt]) {
    if (!value) continue;
    const parsed = Date.parse(value);
    if (Number.isFinite(parsed)) return parsed;
  }
  return undefined;
}

function compareRest(a: PickerEntry, b: PickerEntry): number {
  const vendor = cmp(fold(a.vendor), fold(b.vendor));
  if (vendor !== 0) return vendor;
  const ta = releaseTime(a.model), tb = releaseTime(b.model);
  if (ta !== undefined && tb === undefined) return -1;
  if (ta === undefined && tb !== undefined) return 1;
  if (ta !== undefined && tb !== undefined && ta !== tb) return tb - ta;
  return cmp(fold(a.model.modelId), fold(b.model.modelId)) || cmp(a.model.modelId, b.model.modelId) || cmp(a.model.key, b.model.key);
}

/** True when a KNOWN capability fails an active chip. Unknown never gates. A model a chip rules out is hidden and
 * counted, never listed greyed: the menu lists what can be picked. */
function failsKnownFilter(model: PickerModel, filters: PickerFilters): boolean {
  const caps = model.capabilities;
  if (filters.toolCalling && caps?.tool_calling === false) return true;
  if (filters.reasoning && caps?.reasoning === false) return true;
  if (filters.vision && caps?.input_modalities?.length && !caps.input_modalities.includes('image')) return true;
  if (filters.minContext > 0 && model.inputTokenLimit !== undefined && model.inputTokenLimit < filters.minContext) return true;
  return false;
}

export function matchesQuery(model: PickerModel, query: string): boolean {
  const needle = fold(query.trim());
  return needle === '' || fold(model.modelId).includes(needle) || fold(model.label).includes(needle);
}

export function arrangeModels<M extends PickerModel>(models: readonly M[], context: PickerContext): PickerArrangement<M> {
  const unique = new Map<string, M>();
  for (const model of [...models].sort((a, b) => cmp(a.key, b.key) || cmp(a.modelId, b.modelId))) {
    if (!unique.has(model.key)) unique.set(model.key, model);
  }
  const auto: PickerEntry<M>[] = [], pinned: PickerEntry<M>[] = [], recent: PickerEntry<M>[] = [], rest: PickerEntry<M>[] = [];
  let hiddenByFilters = 0;
  for (const model of unique.values()) {
    if (!matchesQuery(model, context.query)) continue;
    if (isAutoPickerKey(model.key)) { auto.push({ model, tier: 'auto', vendor: vendorOf(model) }); continue; }
    if (failsKnownFilter(model, context.filters)) { hiddenByFilters += 1; continue; }
    const id = pinKey(model.accountId, model.modelId);
    const tier: PickerTier = context.pins.has(id) ? 'pinned' : context.recents.has(id) ? 'recent' : 'rest';
    (tier === 'pinned' ? pinned : tier === 'recent' ? recent : rest).push({ model, tier, vendor: vendorOf(model) });
  }
  const used = (entry: PickerEntry<M>) => context.recents.get(pinKey(entry.model.accountId, entry.model.modelId)) ?? 0;
  pinned.sort((a, b) => cmp(fold(a.model.label), fold(b.model.label)) || cmp(a.model.key, b.model.key));
  recent.sort((a, b) => used(b) - used(a) || cmp(a.model.key, b.model.key));
  rest.sort(compareRest);
  return { entries: [...auto, ...pinned, ...recent, ...rest], hiddenByFilters };
}

/** 128000 -> '128K', 1000000 -> '1M', undefined -> 'context unknown'. */
export function formatContext(tokens: number | undefined): string {
  if (tokens === undefined || !Number.isFinite(tokens) || tokens <= 0) return 'context unknown';
  const trim = (n: number) => String(Number(n.toFixed(1)));
  if (tokens >= 1_000_000) return `${trim(tokens / 1_000_000)}M`;
  if (tokens >= 1000) return `${Math.round(tokens / 1000)}K`;
  return String(tokens);
}

/** Whether a vendor's peak hours, Monday to Friday, hold now. */
function inPeakHours(hours: readonly PricingPeakHours[], now: Date): boolean {
  const day = now.getUTCDay(), minute = now.getUTCHours() * 60 + now.getUTCMinutes();
  return day >= 1 && day <= 5 && hours.some((span) => minute >= span.start_minute_utc && minute < span.end_minute_utc);
}

export function formatPrice(price: PickerPrice | undefined): string {
  if (!price || !price.input_per_million || !price.output_per_million) return 'unpriced';
  // Prices the host lists with a condition Gormlin cannot check, and a price per request beside the tokens.
  if (price.not_applied?.input) return 'price varies';
  if (price.not_applied?.request) return `$${price.input_per_million} in / $${price.output_per_million} out per 1M, and a price per request`;
  if (price.weekday_peak_hours && inPeakHours(price.weekday_peak_hours, new Date())) return `at least $${price.input_per_million} in / $${price.output_per_million} out per 1M at this hour`;
  // A route on this computer charges nothing (the host prices its models at zero).
  if (Number(price.input_per_million) === 0 && Number(price.output_per_million) === 0) return 'Free';
  return `$${price.input_per_million} in / $${price.output_per_million} out per 1M`;
}
