/**
 * The non-secret registration block of an OpenAI-compatible host, and its
 * client-side check. Mirrors internal/seam CompatConnect and
 * internal/provider/compatdialect/presets.go. No value imports: this file is
 * loaded directly by node tests. Nothing here ever sees the API key.
 */
export type CompatHostKind = 'openrouter' | 'fireworks' | 'ollama-cloud' | 'custom';
export type CompatPriceSource = 'listing' | 'operator' | 'unpriced';
export const COMPAT_HOST_KINDS: readonly CompatHostKind[] = ['openrouter', 'fireworks', 'ollama-cloud', 'custom'];
export const COMPAT_PRICE_SOURCES: readonly CompatPriceSource[] = ['listing', 'operator', 'unpriced'];
export const COMPAT_ROUTE_TYPE_ID = 'RT-OPENAI-COMPAT-HTTP' as const;

export interface CompatConnect {
  readonly base_url: string;
  readonly host_kind: CompatHostKind;
  readonly display_name: string;
  readonly price_source: CompatPriceSource;
  readonly operator_input_per_million?: string;
  readonly operator_output_per_million?: string;
}

export interface CompatPreset {
  readonly kind: CompatHostKind; readonly label: string; readonly baseURL: string; readonly priceSource: CompatPriceSource;
}
export const COMPAT_PRESETS: readonly CompatPreset[] = [
  { kind: 'openrouter', label: 'OpenRouter', baseURL: 'https://openrouter.ai/api/v1', priceSource: 'listing' },
  { kind: 'fireworks', label: 'Fireworks', baseURL: 'https://api.fireworks.ai/inference/v1', priceSource: 'unpriced' },
  { kind: 'ollama-cloud', label: 'Ollama Cloud', baseURL: 'https://ollama.com/v1', priceSource: 'unpriced' },
  { kind: 'custom', label: 'Custom host', baseURL: '', priceSource: 'unpriced' },
];

const loopbackHost = (host: string): boolean => host === 'localhost' || host === '[::1]' || /^127(?:\.\d{1,3}){3}$/.test(host);
const decimal = (value: unknown): boolean => typeof value === 'string' && /^\d{1,12}(?:\.\d{1,12})?$/.test(value);

/** True when the URL is https, or http to a loopback host, with no credentials, query or fragment. */
export function compatBaseURLAcceptable(raw: string): boolean {
  if (raw.length === 0 || raw.length > 512 || raw.trim() !== raw) return false;
  let url: URL;
  try { url = new URL(raw); } catch { return false; }
  if (url.username || url.password || url.search || url.hash || !url.hostname) return false;
  return url.protocol === 'https:' || (url.protocol === 'http:' && loopbackHost(url.hostname));
}

/** The one reason a compat block is unacceptable, in words for the form; undefined when it is fine. */
export function compatProblem(compat: unknown): string | undefined {
  const x = compat !== null && typeof compat === 'object' ? compat as Record<string, unknown> : undefined;
  if (!x) return 'Host details are missing.';
  const keys = ['base_url', 'host_kind', 'display_name', 'price_source', 'operator_input_per_million', 'operator_output_per_million'];
  if (Object.keys(x).some((key) => !keys.includes(key))) return 'Host details carry a field Gormlin does not know.';
  if (!COMPAT_HOST_KINDS.includes(x.host_kind as CompatHostKind)) return 'Choose a host.';
  if (typeof x.display_name !== 'string' || x.display_name.length === 0 || x.display_name.length > 120 || x.display_name.trim() !== x.display_name)
    return 'Give the host a display name (up to 120 characters).';
  if (typeof x.base_url !== 'string' || !compatBaseURLAcceptable(x.base_url))
    return 'The base URL must be https, or http only for a loopback host such as localhost.';
  if (!COMPAT_PRICE_SOURCES.includes(x.price_source as CompatPriceSource)) return 'Choose a price source.';
  const hasIn = x.operator_input_per_million !== undefined, hasOut = x.operator_output_per_million !== undefined;
  if (x.price_source === 'operator') {
    if (!decimal(x.operator_input_per_million) || !decimal(x.operator_output_per_million))
      return 'Type both prices as plain decimal dollars per million tokens, for example 0.25.';
  } else if (hasIn || hasOut) return 'Operator prices apply only when the price source is operator.';
  return undefined;
}

/** The compat block is required exactly for openai-compat and refused for every other provider. */
export function compatPresenceOK(provider: unknown, compat: unknown): boolean {
  return provider === 'openai-compat' ? compat !== undefined && compatProblem(compat) === undefined : compat === undefined;
}
