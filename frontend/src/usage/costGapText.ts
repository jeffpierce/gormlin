/** What a cost leaves out, in words. The host sends the codes with every cost that is not complete
 * (seam.UnpricedReasons); such a cost is "at least" its amount. */
const RUNNING = 'request_running';

/** Code to words. An empty text belongs to a code that only follows from another one. */
const WORDS: readonly (readonly [RegExp, string])[] = [
  [/^(input|output|cache_\w+)_usage_unobserved$|^input_cache_breakdown_unobserved$/, ''],
  [/^peak_hour_not_counted$/, 'at this hour DeepSeek charges double, except on Chinese holidays'],
  [/^peak_change_not_counted$/, 'the request ran across a change of DeepSeek’s price, and its page does not say which time counts'],
  [/^reasoning_tokens_unobserved$/, 'the provider did not report the reasoning, which it bills as output'],
  [/price_depends_on_time$/, 'the price depends on the time of day'],
  [/price_condition_unknown$/, 'the price has a condition Gormlin does not know'],
  [/price_unreadable$/, 'a price in the provider’s list could not be read'],
  [/^request_price_not_counted$/, 'the provider also charges a price per request'],
  [/image_price_differs$/, 'pictures have a price of their own'],
  [/reasoning_price_differs$/, 'reasoning has a price of its own, so the output is not counted'],
  [/^cache_read_tokens_unobserved$/, 'the provider did not say how much input came from its cache, so the input is not counted'],
  [/^cache_write_tokens_unobserved$/, 'the provider did not say how much it wrote to its cache, so the input is not counted'],
  [/^cache_write_duration/, 'the provider did not say how long it keeps the cached input'],
  [/^input_tokens_unobserved$/, 'the provider did not report the input'],
  [/^output_tokens_unobserved$/, 'the provider did not report the output'],
  [/context|request_size/, 'the price for a request of this size is not known'],
  [/^cache_read_(applicable|category)/, 'cached input has no price'],
  [/^cache_write\w*_(applicable|category)/, 'writing to the cache has no price'],
  [/^(input|output)_(applicable|category)|^exact_model_identity/, 'the model has no price'],
  [/pricing_snapshot|pricing_status|pricing_estimate/, 'the prices are not loaded'],
  [/service_tier/, 'the price tier is not known'],
  [/off_peak|rate_period/, 'the price at that hour is not known'],
  [/^usage_coverage_estimated$/, 'the provider reported no tokens, they are an estimate'],
  [/^usage_coverage_/, 'the provider’s token counts are incomplete'],
  [/^estimate_coverage_/, 'the reason was not saved'],
  [/currency/, 'the prices are in more than one currency'],
  [/^image_/, 'part of the image cost is not known'],
  [/^cache_counts_|disagree$|^negative_/, 'the provider’s token counts do not add up'],
  [/^request_running$/, 'a request is still running'],
];
const UNKNOWN = 'some costs could not be worked out';

/** Each reason once, in words. Empty when there are no codes. */
export function costGapReasons(codes: readonly string[] | undefined): readonly string[] {
  const said = WORDS.filter(([pattern]) => codes?.some((code) => code !== '' && WORDS.find(([first]) => first.test(code))?.[0] === pattern))
    .map(([, words]) => words).filter(Boolean);
  if (codes?.some((code) => !WORDS.some(([pattern]) => pattern.test(code)))) said.push(UNKNOWN);
  return said.length || !codes?.length ? said : [UNKNOWN];
}

export const costGapText = (codes: readonly string[] | undefined): string => costGapReasons(codes).join('; ');

/** The codes without a request that still runs: its cost comes when it ends and is not missing. */
export const settledGaps = (codes: readonly string[]): readonly string[] => codes.filter((code) => code !== RUNNING);

/** The codes of one kind of cost over a window's models. */
export function kindGaps(valuation: { readonly models: readonly { readonly kind: string; readonly unpriced_reasons?: readonly string[] }[] } | undefined, kind: string): readonly string[] {
  return [...new Set((valuation?.models ?? []).filter((model) => model.kind === kind).flatMap((model) => model.unpriced_reasons ?? []))];
}
