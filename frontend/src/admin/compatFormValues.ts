import { compatProblem, type CompatConnect, type CompatHostKind } from '../bridge/compatConnect';
import { compatHostOnThisComputer } from '../bridge/compatHostPlace';
import type { CompatPreset } from '../bridge/generated/providers.gen';
import { defaultPriceSource, followPlace, priceProblem, type CompatPricePlace, type CompatPriceValues } from './compatPriceChoice';

/*
 * The add form's values and how an edit changes them. Pure, so the form's
 * tests drive the same transitions the form does. Where the host is comes from
 * the typed URL (the host's own rule, mirrored); whether Gormlin reads the
 * host's price list or its published page comes from the host's presets.
 */

export interface CompatFormValues extends CompatPriceValues {
  readonly kind: CompatHostKind;
  readonly displayName: string;
  readonly baseURL: string;
}

export interface CompatFormState {
  readonly values: CompatFormValues;
  /** The person picked a price source or typed a price; an untouched price follows the URL. */
  readonly priceChosen: boolean;
  /** One line near the price saying why the choice changed. */
  readonly priceNote?: string;
}

/** The registration block the host receives. */
export function compatBlock(v: CompatFormValues): CompatConnect {
  return { base_url: v.baseURL.trim(), host_kind: v.kind, display_name: v.displayName.trim(), price_source: v.priceSource,
    ...(v.priceSource === 'operator' ? { operator_input_per_million: v.inputPrice.trim(), operator_output_per_million: v.outputPrice.trim(),
      ...(v.cachedPrice.trim() ? { operator_cached_input_per_million: v.cachedPrice.trim() } : {}) } : {}) };
}

/**
 * What stops Connect, each shown beside what it is about: `form` for the host details other than the
 * price (under the form), `price` for the price (under the price). `any` is the first of them.
 */
export function compatFormProblems(values: CompatFormValues, place: CompatPricePlace): { readonly form?: string; readonly price?: string; readonly any?: string } {
  const form = compatProblem(compatBlock({ ...values, priceSource: 'listing' }));
  const price = priceProblem(values, place);
  return { form, price, any: form ?? price ?? compatProblem(compatBlock(values)) };
}

export function compatFormPlace(kind: CompatHostKind, baseURL: string, presets: readonly CompatPreset[] | null): CompatPricePlace {
  const preset = presets?.find((p) => p.kind === kind);
  return { onThisComputer: compatHostOnThisComputer(baseURL.trim()),
    readsPriceList: preset?.reads_price_list ?? false,
    publishedPrices: (preset?.published_prices || preset?.published_price_hosts?.includes(httpsHost(baseURL))) ?? false };
}

/** The https address a URL names, without its default port; empty for any other URL. */
function httpsHost(baseURL: string): string {
  try { const url = new URL(baseURL.trim()); return url.protocol === 'https:' ? url.host : ''; } catch { return ''; }
}

/** A preset's starting values: its name and URL, and the starting price for where that URL is. */
export function compatFormFromPreset(kind: CompatHostKind, presets: readonly CompatPreset[] | null): CompatFormState {
  const preset = presets?.find((p) => p.kind === kind);
  const baseURL = preset?.base_url ?? '';
  return { priceChosen: false, values: { kind, displayName: kind === 'custom' || !preset ? '' : preset.label, baseURL,
    priceSource: defaultPriceSource(compatFormPlace(kind, baseURL, presets)), inputPrice: '', outputPrice: '', cachedPrice: '' } };
}

/** One edit. A price edit is the person's choice; any other edit lets the price follow where the host now is. */
export function editCompatForm(state: CompatFormState, patch: Partial<CompatFormValues>, presets: readonly CompatPreset[] | null): CompatFormState {
  const values = { ...state.values, ...patch };
  if (patch.priceSource !== undefined || patch.inputPrice !== undefined || patch.outputPrice !== undefined || patch.cachedPrice !== undefined) return { values, priceChosen: true };
  const place = compatFormPlace(values.kind, values.baseURL, presets);
  const followed = followPlace(values, place, state.priceChosen);
  const note = followed.note ?? (place.onThisComputer ? undefined : state.priceNote);
  return { values: { ...values, ...followed.values }, priceChosen: state.priceChosen, ...(note ? { priceNote: note } : {}) };
}
