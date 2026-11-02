import { Schema } from '../bridge/schemaNames';
import type {
  PricingClient,
  PricingEstimate,
  PricingRate,
  PricingRefreshPolicy,
  PricingSnapshot,
  PricingSnapshotMetadata,
  PricingStatus,
  PricingVendor,
} from './pricingWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;
function object(value: unknown, label: string): Record<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Pricing ${label} reply is malformed.`);
  return value as Record<string, unknown>;
}
function text(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Pricing ${label} reply is malformed.`);
  return value;
}
function array<T>(value: unknown, label: string): readonly T[] {
  if (!Array.isArray(value)) throw new Error(`Pricing ${label} reply is malformed.`);
  return value as readonly T[];
}
function optionalText(row: Record<string, unknown>, key: string, label: string): string | undefined {
  return row[key] === undefined ? undefined : text(row[key], `${label}.${key}`);
}
function nullableText(value: unknown, label: string): string | null {
  return value === null ? null : text(value, label);
}
function moneyText(value: unknown, label: string): string | null {
  if (value === null) return null;
  const result = text(value, label);
  if (!/^(0|[1-9]\d*)(?:\.\d+)?$/.test(result)) throw new Error(`Pricing ${label} is not an exact nonnegative decimal.`);
  return result;
}
function optionalMoney(row: Record<string, unknown>, key: string, label: string): string | undefined {
  if (row[key] === undefined) return undefined;
  const value = moneyText(row[key], `${label}.${key}`);
  if (value === null) throw new Error(`Pricing ${label}.${key} must be omitted or an exact decimal.`);
  return value;
}
function refreshPolicy(value: unknown): PricingRefreshPolicy | undefined {
  if (value === undefined || value === null) return undefined;
  const row = object(value, 'refresh_policy');
  if (typeof row.enabled !== 'boolean'
    || typeof row.check_interval_seconds !== 'number'
    || !Number.isSafeInteger(row.check_interval_seconds)
    || row.check_interval_seconds <= 0
    || typeof row.max_age_seconds !== 'number'
    || !Number.isSafeInteger(row.max_age_seconds)
    || row.max_age_seconds <= 0) {
    throw new Error('Pricing refresh policy reply is malformed.');
  }
  return {
    enabled: row.enabled,
    check_interval_seconds: row.check_interval_seconds,
    max_age_seconds: row.max_age_seconds,
  };
}
const read = (request: Request, action: string, fields: Record<string, unknown> = {}): Promise<unknown> =>
  request('query', Schema.PricingRead, { action, ...fields }, [Schema.PricingRead], 15_000);

function parseSnapshotMetadata(value: unknown, label: string, allowRates = false): PricingSnapshotMetadata {
  const row = object(value, label);
  if ('rates' in row && !allowRates) throw new Error(`Pricing ${label} metadata unexpectedly contains rate rows.`);
  const vendor = text(row.vendor_id, `${label}.vendor_id`);
  if (vendor !== 'openai' && vendor !== 'anthropic' && vendor !== 'gemini' && vendor !== 'ollama') throw new Error(`Pricing ${label}.vendor_id is unsupported.`);
  return {
    snapshot_id: text(row.snapshot_id, `${label}.snapshot_id`),
    vendor_id: vendor,
    source_url: text(row.source_url, `${label}.source_url`),
    content_sha256: text(row.content_sha256, `${label}.content_sha256`),
    observed_at: text(row.observed_at, `${label}.observed_at`),
    effective_date: optionalText(row, 'effective_date', label),
    parser_version: text(row.parser_version, `${label}.parser_version`),
    calculation_version: text(row.calculation_version, `${label}.calculation_version`),
    currency: text(row.currency, `${label}.currency`),
  };
}

function parsePricingRate(value: unknown, label: string): PricingRate {
  const row = object(value, label);
  const minimum = row.context_min_inclusive;
  const maximum = row.context_max_exclusive;
  for (const [name, bound] of [['context_min_inclusive', minimum], ['context_max_exclusive', maximum]] as const) {
    if (bound !== undefined && (!Number.isSafeInteger(bound) || (bound as number) < 0)) {
      throw new Error(`Pricing ${label}.${name} is malformed.`);
    }
  }
  if (typeof row.available !== 'boolean') throw new Error(`Pricing ${label}.available is malformed.`);
  let offPeakWindow: PricingRate['off_peak_window'];
  if (row.off_peak_window !== undefined) {
    const window = object(row.off_peak_window, `${label}.off_peak_window`);
    const start = window.weekday_peak_start_minute_utc;
    const end = window.weekday_peak_end_minute_utc;
    if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end) || (start as number) < 0 || (start as number) >= (end as number) || (end as number) > 1440
      || typeof window.weekend_off_peak_all_day !== 'boolean') throw new Error(`Pricing ${label}.off_peak_window is malformed.`);
    offPeakWindow = { weekday_peak_start_minute_utc: start as number, weekday_peak_end_minute_utc: end as number,
      weekend_off_peak_all_day: window.weekend_off_peak_all_day };
  }
  return {
    vendor_id: text(row.vendor_id, `${label}.vendor_id`),
    vendor_model_id: optionalText(row, 'vendor_model_id', label),
    model_display_name: text(row.model_display_name, `${label}.model_display_name`),
    model_observation_id: optionalText(row, 'model_observation_id', label),
    model_documentation_url: optionalText(row, 'model_documentation_url', label),
    service_tier: text(row.service_tier, `${label}.service_tier`),
    rate_period: optionalText(row, 'rate_period', label),
    ...(offPeakWindow === undefined ? {} : { off_peak_window: offPeakWindow }),
    context_band: optionalText(row, 'context_band', label),
    context_min_inclusive: minimum as number | undefined,
    context_max_exclusive: maximum as number | undefined,
    category: text(row.category, `${label}.category`),
    currency: text(row.currency, `${label}.currency`),
    price_per_million_tokens: optionalMoney(row, 'price_per_million_tokens', label),
    available: row.available,
    source_locator: text(row.source_locator, `${label}.source_locator`),
  };
}

export function parsePricingSnapshot(value: unknown, label = 'snapshot'): PricingSnapshot {
  const row = object(value, label);
  const metadata = parseSnapshotMetadata(row, label, true);
  if (!Array.isArray(row.rates)) throw new Error(`Pricing ${label}.rates is malformed.`);
  return {
    ...metadata,
    rates: row.rates.map((rate, index) => parsePricingRate(rate, `${label}.rates[${index}]`)),
  };
}

export function parsePricingEstimate(value: unknown, label = 'estimate'): PricingEstimate {
  const row = object(value, label);
  const kind = text(row.kind, `${label}.kind`);
  if (kind !== 'api_equivalent' && kind !== 'estimated_api_cost') {
    throw new Error(`Pricing ${label}.kind is not recognized.`);
  }
  if (!Array.isArray(row.components) || !Array.isArray(row.missing_categories)) {
    throw new Error(`Pricing ${label} components or missing categories are malformed.`);
  }
  const components = row.components.map((item, index) => {
    const component = object(item, `${label}.components[${index}]`);
    const tokens = component.observed_tokens;
    if (tokens !== undefined && (!Number.isSafeInteger(tokens) || (tokens as number) < 0)) {
      throw new Error(`Pricing ${label}.components[${index}].observed_tokens is malformed.`);
    }
    const units = component.units;
    if (units !== undefined && (!Number.isSafeInteger(units) || (units as number) < 0)) throw new Error(`Pricing ${label}.components[${index}].units is malformed.`);
    const unitPrice = optionalMoney(component, 'unit_price', `${label}.components[${index}]`);
    const pricePerMillion = optionalMoney(component, 'price_per_million_tokens', `${label}.components[${index}]`);
    const amount = optionalMoney(component, 'amount', `${label}.components[${index}]`);
    return {
      category: text(component.category, `${label}.components[${index}].category`),
      ...(tokens === undefined ? {} : { observed_tokens: tokens as number }),
      ...(pricePerMillion === undefined ? {} : { price_per_million_tokens: pricePerMillion }),
      ...(amount === undefined ? {} : { amount }),
      ...(units === undefined ? {} : { units: units as number, unit: optionalText(component, 'unit', `${label}.components[${index}]`) ?? 'unit' }),
      ...(unitPrice === undefined ? {} : { unit_price: unitPrice }),
      ...(optionalText(component, 'currency', `${label}.components[${index}]`) === undefined
        ? {} : { currency: optionalText(component, 'currency', `${label}.components[${index}]`) }),
      coverage: text(component.coverage, `${label}.components[${index}].coverage`),
      ...(optionalText(component, 'rate_period', `${label}.components[${index}]`) === undefined
        ? {} : { rate_period: optionalText(component, 'rate_period', `${label}.components[${index}]`) }),
      ...(optionalText(component, 'rate_basis', `${label}.components[${index}]`) === undefined
        ? {} : { rate_basis: optionalText(component, 'rate_basis', `${label}.components[${index}]`) }),
      ...(optionalText(component, 'reason', `${label}.components[${index}]`) === undefined
        ? {} : { reason: optionalText(component, 'reason', `${label}.components[${index}]`) }),
    };
  });
  const missing = row.missing_categories.map((item, index) => text(item, `${label}.missing_categories[${index}]`));
  return {
    estimate_id: text(row.estimate_id, `${label}.estimate_id`),
    attempt_id: text(row.attempt_id, `${label}.attempt_id`),
    measurement_fingerprint: optionalText(row, 'measurement_fingerprint', label),
    original_estimate_id: optionalText(row, 'original_estimate_id', label),
    vendor_id: text(row.vendor_id, `${label}.vendor_id`),
    vendor_model_id: text(row.vendor_model_id, `${label}.vendor_model_id`),
    model_display_name: text(row.model_display_name, `${label}.model_display_name`),
    service_tier: text(row.service_tier, `${label}.service_tier`),
    service_tier_basis: optionalText(row, 'service_tier_basis', label),
    kind,
    amount: moneyText(row.amount, `${label}.amount`),
    valued_subtotal: optionalMoney(row, 'valued_subtotal', label),
    currency: nullableText(row.currency, `${label}.currency`),
    coverage: text(row.coverage, `${label}.coverage`),
    missing_categories: missing,
    pricing_snapshot_id: optionalText(row, 'pricing_snapshot_id', label),
    calculation_version: text(row.calculation_version, `${label}.calculation_version`),
    calculated_at: text(row.calculated_at, `${label}.calculated_at`),
    components,
  };
}

export function pricingRequests(request: Request): PricingClient {
  return {
    async pricingStatus() {
      const row = object(await request('query', Schema.PricingStatus, {}, [Schema.PricingStatus], 10_000), 'status');
      return {
        observed_at: text(row.observed_at, 'status.observed_at'),
        refresh_policy: refreshPolicy(row.refresh_policy),
        sources: array<PricingStatus>(row.sources, 'status.sources'),
      };
    },
    async pricingSnapshots(vendor_id: PricingVendor, cursor?: string) {
      const row = object(await read(request, 'snapshots', {
        vendor_id,
        limit: 20,
        ...(cursor === undefined ? {} : { cursor }),
      }), 'snapshots');
      const replyVendor = text(row.vendor_id, 'snapshots.vendor_id');
      if (replyVendor !== vendor_id) throw new Error('Pricing snapshot page vendor does not match the request.');
      const snapshots = array<unknown>(row.snapshots, 'snapshots.snapshots').map((item, index) => parseSnapshotMetadata(item, `snapshots.snapshots[${index}]`));
      if (snapshots.some((item) => item.vendor_id !== vendor_id)) throw new Error('Pricing snapshot page contains a different vendor.');
      return {
        vendor_id: replyVendor,
        snapshots,
        next_cursor: row.next_cursor === undefined ? '' : text(row.next_cursor, 'snapshots.next_cursor'),
      };
    },
    async pricingSnapshot(snapshot_id) { return parsePricingSnapshot(await read(request, 'snapshot', { snapshot_id })); },
    async pricingEstimate(estimate_id) { return parsePricingEstimate(await read(request, 'estimate', { estimate_id })); },
    async refreshPricing(vendor_id) {
      const row = object(await request('command', Schema.PricingRefresh, { vendor_id }, [Schema.PricingRefresh], 50_000), 'refresh');
      return { status: object(row.status, 'refresh.status') as unknown as PricingStatus,
        ...(row.snapshot === undefined || row.snapshot === null ? {} : { snapshot: parsePricingSnapshot(row.snapshot, 'refresh.snapshot') }) };
    },
    async recalculatePricing(estimate_id, snapshot_id) {
      return parsePricingEstimate(await request('command', Schema.PricingRecalculate, { estimate_id, snapshot_id }, [Schema.PricingRecalculate], 15_000), 'recalculation');
    },
  };
}
