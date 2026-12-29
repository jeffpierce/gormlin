import type { PricingPeakHours } from './generated/common.gen';

/** Optional, open provider facts. Missing or invalid fields remain unknown. */
export interface CapabilityFlag { readonly supported?: boolean }
/**
 * Where effort facts came from when the provider's listing did not report them (seam.ModelEffortBasis).
 * kind: published | unpublished | family | not_reasoning | effort_not_accepted | unrecognized.
 * pro: the host offered the levels every published pro model accepts (unpublished/family only).
 */
export interface EffortBasis { readonly kind: string; readonly model?: string; readonly source_url?: string; readonly pro?: boolean }
export interface EffortCapabilities extends CapabilityFlag {
  readonly levels?: Readonly<Record<string, CapabilityFlag>>;
  readonly default?: string;
  readonly basis?: EffortBasis;
}
/** Provider-native thinking control; booleans keep "true"/"false" strings. Mirrors seam.ModelThinkingValue. */
export interface ThinkingValue { readonly type: 'boolean' | 'string'; readonly value: string }
export interface ThinkingCapabilities extends CapabilityFlag {
  readonly types?: Readonly<Record<string, CapabilityFlag>>;
  readonly values?: readonly ThinkingValue[];
  readonly default?: ThinkingValue;
}
export interface ModelCapabilities {
  readonly effort?: EffortCapabilities;
  readonly thinking?: ThinkingCapabilities;
  /** Route-reported input modalities (seam.ModelCapabilities.InputModalities); absent means unknown. */
  readonly input_modalities?: readonly string[];
  /** How the model makes images on this route (seam.ModelCapabilities.ImageOutput): 'account_opt_in' = hosted tool once the account opts in. */
  readonly image_output?: string;
  /** Listing observation from an OpenAI-format host; undefined is unknown and never gates a filter. */
  readonly tool_calling?: boolean;
  readonly reasoning?: boolean;
}
/** The rate a host's own listing states, decimal USD strings per million tokens (seam.ModelListedPrice). */
export interface ModelListedPrice { readonly input_per_million: string; readonly output_per_million: string; readonly not_applied?: Readonly<Record<string, string>>; readonly weekday_peak_hours?: readonly PricingPeakHours[] }

/**
 * Whether the selected model takes images, from the same retained fact the host's image gate reads on
 * every route (message/images.go adapterSupportsImageInput): a reported list with "image" accepts, a
 * reported list without it does not, no list is not reported (the route's adapter decides when you send).
 */
export type ImageInputSupport = 'accepted' | 'not_accepted' | 'not_reported';
export function imageInputSupport(capabilities: ModelCapabilities | undefined): ImageInputSupport {
  const modalities = capabilities?.input_modalities;
  if (!modalities?.length) return 'not_reported';
  return modalities.includes('image') ? 'accepted' : 'not_accepted';
}
export const imageInputLabel: Readonly<Record<ImageInputSupport, string>> = {
  accepted: 'Accepts images', not_accepted: 'Text only, no images', not_reported: 'Image input not reported',
};
/**
 * Whether a route serves many makers' models: Ollama and OpenAI-format hosts (OpenRouter, Fireworks and
 * the like), where a listing that leaves image input out is a real unknown. Anthropic, OpenAI and Google
 * serve their own models and publish what each accepts, so a listing that leaves it out is no doubt about
 * it and nothing is said; a model that refuses an image says so through the provider when you send. A row
 * whose route is not known is treated as a host.
 */
export function routeServesOtherMakersModels(routeTypeId: string | undefined): boolean {
  return !routeTypeId || routeTypeId.startsWith('RT-OLLAMA-') || routeTypeId.startsWith('RT-OPENAI-COMPAT-');
}
/** The picker row's image words; empty when a model maker's own route simply did not list them. */
export function imageInputCaption(capabilities: ModelCapabilities | undefined, routeTypeId: string | undefined): string {
  const support = imageInputSupport(capabilities);
  return support === 'not_reported' && !routeServesOtherMakersModels(routeTypeId) ? '' : imageInputLabel[support];
}

type Row = Record<string, unknown>;
const isRow = (value: unknown): value is Row => value !== null && typeof value === 'object' && !Array.isArray(value);
const token = (value: unknown): value is string => typeof value === 'string' && value.length > 0 && value.length <= 128 && !/[\u0000-\u001f]/.test(value);
function flag(value: unknown): CapabilityFlag | undefined {
  if (!isRow(value)) return undefined;
  return typeof value.supported === 'boolean' ? { supported: value.supported } : {};
}
function tokenMap(value: unknown): Readonly<Record<string, CapabilityFlag>> | undefined {
  if (!isRow(value) || Object.keys(value).length > 256) return undefined;
  const entries = Object.entries(value).filter(([key, item]) => token(key) && isRow(item));
  return entries.length ? Object.fromEntries(entries.map(([key, item]) => [key, flag(item) ?? {}])) : undefined;
}
function effortBasis(value: unknown): EffortBasis | undefined {
  if (!isRow(value) || !token(value.kind)) return undefined;
  const url = value.source_url;
  return { kind: value.kind, ...(token(value.model) ? { model: value.model } : {}),
    ...(typeof url === 'string' && url.length <= 512 && url.startsWith('https://') ? { source_url: url } : {}),
    ...(value.pro === true ? { pro: true } : {}) };
}
function effort(value: unknown): EffortCapabilities | undefined {
  if (!isRow(value)) return undefined;
  const supported = typeof value.supported === 'boolean' ? value.supported : undefined;
  const levels = tokenMap(value.levels), defaultValue = token(value.default) ? value.default : undefined;
  const basis = effortBasis(value.basis);
  return supported === undefined && levels === undefined && defaultValue === undefined && basis === undefined ? undefined
    : { ...(supported === undefined ? {} : { supported }), ...(levels ? { levels } : {}), ...(defaultValue ? { default: defaultValue } : {}), ...(basis ? { basis } : {}) };
}
function thinkingValue(value: unknown): ThinkingValue | undefined {
  return isRow(value) && (value.type === 'boolean' || value.type === 'string') && token(value.value)
    && (value.type === 'string' || value.value === 'true' || value.value === 'false')
    ? { type: value.type, value: value.value } : undefined;
}
function thinking(value: unknown): ThinkingCapabilities | undefined {
  if (!isRow(value)) return undefined;
  const supported = typeof value.supported === 'boolean' ? value.supported : undefined, types = tokenMap(value.types);
  const values = Array.isArray(value.values) && value.values.length <= 64
    ? value.values.map(thinkingValue).filter((item): item is ThinkingValue => item !== undefined) : [];
  const defaultValue = thinkingValue(value.default);
  return supported === undefined && types === undefined && !values.length && !defaultValue ? undefined
    : { ...(supported === undefined ? {} : { supported }), ...(types ? { types } : {}),
      ...(values.length ? { values } : {}), ...(defaultValue ? { default: defaultValue } : {}) };
}
function modalities(value: unknown): readonly string[] | undefined {
  if (!Array.isArray(value) || value.length > 16) return undefined;
  const list = value.filter(token);
  return list.length ? list : undefined;
}
export function parseModelCapabilities(value: unknown): ModelCapabilities | undefined {
  if (!isRow(value)) return undefined;
  const e = effort(value.effort), t = thinking(value.thinking), m = modalities(value.input_modalities);
  const image = token(value.image_output) ? value.image_output : undefined;
  const tools = typeof value.tool_calling === 'boolean' ? value.tool_calling : undefined;
  const reasoning = typeof value.reasoning === 'boolean' ? value.reasoning : undefined;
  return e || t || m || image || tools !== undefined || reasoning !== undefined ? {
    ...(tools === undefined ? {} : { tool_calling: tools }), ...(reasoning === undefined ? {} : { reasoning }), ...(e ? { effort: e } : {}), ...(t ? { thinking: t } : {}), ...(m ? { input_modalities: m } : {}),
    ...(image ? { image_output: image } : {}) } : undefined;
}

export interface ModelFactFields {
  readonly capabilities?: ModelCapabilities;
  readonly line?: string;
  readonly released_at?: string;
  readonly created_at?: string;
  readonly lifecycle?: string;
  readonly listed_price?: ModelListedPrice;
}
function listedPrice(value: unknown): ModelListedPrice | undefined {
  if (!isRow(value)) return undefined;
  const decimal = (v: unknown): v is string => typeof v === 'string' && /^\d{1,12}(?:\.\d{1,12})?$/.test(v);
  return decimal(value.input_per_million) && decimal(value.output_per_million)
    ? { input_per_million: value.input_per_million, output_per_million: value.output_per_million,
      ...(isRow(value.not_applied) ? { not_applied: value.not_applied as Readonly<Record<string, string>> } : {}),
      ...(Array.isArray(value.weekday_peak_hours) ? { weekday_peak_hours: value.weekday_peak_hours as readonly PricingPeakHours[] } : {}) } : undefined;
}
export function parseModelFactFields(value: unknown): ModelFactFields {
  if (!isRow(value)) return {};
  const capabilities = parseModelCapabilities(value.capabilities);
  const line = token(value.line) ? value.line : undefined;
  const lifecycle = token(value.lifecycle) ? value.lifecycle : undefined;
  const released = value.released_at;
  const created = value.created_at;
  const isoDate = (date: unknown): date is string => typeof date === 'string'
    && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(date)
    && !Number.isNaN(Date.parse(date));
  const released_at = isoDate(released) ? released : undefined;
  const created_at = isoDate(created) ? created : undefined;
  const price = listedPrice(value.listed_price);
  return { ...(price ? { listed_price: price } : {}), ...(capabilities ? { capabilities } : {}), ...(line ? { line } : {}), ...(released_at ? { released_at } : {}), ...(created_at ? { created_at } : {}), ...(lifecycle ? { lifecycle } : {}) };
}

/** label overrides the generic capitalization; disabledReason marks a non-selectable placeholder. */
export interface EffortChoice { readonly value: string; readonly note?: string; readonly label?: string; readonly disabledReason?: string }
const knownEffortOrder = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];
const effortLabels: Readonly<Record<string, string>> = { xhigh: 'XHigh' };
/** Display name for a native effort token: "XHigh" for xhigh, otherwise the token capitalized. */
export function effortLevelLabel(level: string): string {
  return effortLabels[level] ?? (level.length === 0 ? level : level.charAt(0).toUpperCase() + level.slice(1));
}
const effortRank = (level: string): number => { const i = knownEffortOrder.indexOf(level.toLowerCase()); return i < 0 ? knownEffortOrder.length : i; };

/** The concrete menu a model offers: levels not marked unsupported, in intensity order. Mirrors seam.AdvertisedEffortLevels. */
export interface AdvertisedEffort { readonly levels: readonly string[]; readonly default?: string }
export function advertisedEffort(capabilities: ModelCapabilities | undefined): AdvertisedEffort {
  const facts = capabilities?.effort;
  if (!facts || facts.supported === false) return { levels: [] };
  const levels = Object.entries(facts.levels ?? {}).filter(([level, item]) => level !== 'provider_default' && item.supported !== false)
    .map(([level]) => level).sort((a, b) => effortRank(a) - effortRank(b) || (a < b ? -1 : a > b ? 1 : 0));
  return { levels, ...(facts.default && levels.includes(facts.default) ? { default: facts.default } : {}) };
}

/** Only the model's own levels: never a "Default"/"Provider default" entry. Empty when the model advertises none. */
export function effortChoices(capabilities: ModelCapabilities | undefined): readonly EffortChoice[] {
  return advertisedEffort(capabilities).levels.map((value) => ({ value }));
}

export type ConcreteEffortSource = 'chat' | 'agent' | 'admin' | 'model' | 'fallback' | 'none';
/**
 * Which level the composer shows, and the backend sends, for a model with advertised levels.
 * Mirrors seam.ResolveConcreteEffort (internal/seam/effort_advertised.go): a valid chat override; the
 * agent/Admin default if it is a level; the advertised default; "medium"; the first level. Nothing when
 * the model advertises no levels. `inherited` is the host's agent/Admin default with the chat override left out.
 */
export function resolveConcreteEffort(advertised: AdvertisedEffort, chat: string, inherited: string,
  inheritedSource: 'agent' | 'admin'): { readonly value: string; readonly source: ConcreteEffortSource } {
  const { levels } = advertised;
  if (levels.length === 0) return { value: '', source: 'none' };
  if (chat !== '' && levels.includes(chat)) return { value: chat, source: 'chat' };
  if (inherited !== '' && levels.includes(inherited)) return { value: inherited, source: inheritedSource };
  if (advertised.default) return { value: advertised.default, source: 'model' };
  if (levels.includes('medium')) return { value: 'medium', source: 'fallback' };
  return { value: levels[0], source: 'fallback' };
}
