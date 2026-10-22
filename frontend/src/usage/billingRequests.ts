import type { BillingMoney, BillingReport, BillingReportPage, BillingRow, BillingSourceConfig, BillingSourceView, BillingSummary } from './billingWire';

type Row = Record<string, unknown>;
const MAX_TEXT = 4096;
const MAX_ROWS = 10000;

function object(value: unknown, label: string): Row {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed billing ${label}.`);
  return value as Row;
}
function string(value: unknown, label: string, max = MAX_TEXT): string {
  if (typeof value !== 'string' || value.length > max) throw new Error(`Malformed billing ${label}.`);
  return value;
}
function timestamp(value: unknown, label: string): string {
  const result = string(value, label, 64);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$/.test(result) || !Number.isFinite(Date.parse(result))) {
    throw new Error(`Malformed billing ${label}.`);
  }
  return result;
}
function boundedStrings(value: unknown, label: string): readonly string[] {
  if (!Array.isArray(value) || value.length > 1024) throw new Error(`Malformed billing ${label}.`);
  return value.map((item, index) => string(item, `${label}[${index}]`, 512));
}
function source(value: unknown, label: string): BillingSourceConfig {
  const row = object(value, label);
  return {
    id: string(row.id, `${label}.id`, 512), label: string(row.label, `${label}.label`),
    vendor_id: string(row.vendor_id, `${label}.vendor_id`, 128), enabled: typeof row.enabled === 'boolean' ? row.enabled : (() => { throw new Error(`Malformed billing ${label}.enabled.`); })(),
    credential_environment: string(row.credential_environment, `${label}.credential_environment`, 512),
    organization_id: row.organization_id === undefined ? undefined : string(row.organization_id, `${label}.organization_id`, 512),
    project_ids: row.project_ids === undefined ? undefined : boundedStrings(row.project_ids, `${label}.project_ids`),
    api_key_ids: row.api_key_ids === undefined ? undefined : boundedStrings(row.api_key_ids, `${label}.api_key_ids`),
    workspace_ids: row.workspace_ids === undefined ? undefined : boundedStrings(row.workspace_ids, `${label}.workspace_ids`),
  };
}
function money(value: unknown, label: string): BillingMoney {
  const row = object(value, label);
  const amount = string(row.amount, `${label}.amount`, 128);
  if (!/^-?(?:0|[1-9]\d*)(?:\.\d+)?$/.test(amount)) throw new Error(`Malformed billing ${label}.amount.`);
  const currency = string(row.currency, `${label}.currency`, 3);
  if (!/^[A-Z]{3}$/.test(currency)) throw new Error(`Malformed billing ${label}.currency.`);
  return { amount, currency };
}
function moneyList(value: unknown, label: string): readonly BillingMoney[] {
  if (!Array.isArray(value) || value.length > 128) throw new Error(`Malformed billing ${label}.`);
  return value.map((item, index) => money(item, `${label}[${index}]`));
}
function billingRow(value: unknown, label: string): BillingRow {
  const entry = object(value, label);
  const dimensions = object(entry.dimensions, `${label}.dimensions`);
  const keys = Object.keys(dimensions);
  if (keys.length > 128) throw new Error(`Malformed billing ${label}.dimensions.`);
  return {
    window_start: timestamp(entry.window_start, `${label}.window_start`),
    window_end: timestamp(entry.window_end, `${label}.window_end`),
    money: money(entry.money, `${label}.money`),
    dimensions: Object.fromEntries(keys.map((key) => [string(key, 'dimension key', 256), string(dimensions[key], 'dimension value')])),
  };
}
function report(value: unknown, label: string): BillingReport {
  const row = object(value, label);
  if (!Array.isArray(row.rows) || row.rows.length > MAX_ROWS) throw new Error(`Malformed billing ${label}.rows.`);
  if (!Array.isArray(row.page_sha256) || row.page_sha256.length > 10000) throw new Error(`Malformed billing ${label}.page_sha256.`);
  const rowCount = row.row_count === undefined ? row.rows.length : row.row_count;
  if (!Number.isSafeInteger(rowCount) || (rowCount as number) < 0) throw new Error(`Malformed billing ${label}.row_count.`);
  const rowsOmitted = row.rows_omitted === undefined ? false : row.rows_omitted;
  if (typeof rowsOmitted !== 'boolean' || (rowCount as number) < row.rows.length || (!rowsOmitted && rowCount !== row.rows.length)) {
    throw new Error(`Malformed billing ${label}.rows_omitted.`);
  }
  const rows: BillingRow[] = row.rows.map((item, index) => billingRow(item, `${label}.rows[${index}]`));
  return {
    id: string(row.id, `${label}.id`, 512),
    previous_report_id: row.previous_report_id === undefined ? undefined : string(row.previous_report_id, `${label}.previous_report_id`, 512),
    source: source(row.source, `${label}.source`), source_digest: string(row.source_digest, `${label}.source_digest`, 256),
    observed_organization_id: row.observed_organization_id === undefined ? undefined : string(row.observed_organization_id, `${label}.observed_organization_id`, 512),
    organization_sha256: row.organization_sha256 === undefined ? undefined : (() => {
      const hash = string(row.organization_sha256, `${label}.organization_sha256`, 64);
      if (!/^[a-f0-9]{64}$/.test(hash)) throw new Error(`Malformed billing ${label}.organization_sha256.`);
      return hash;
    })(),
    observed_at: timestamp(row.observed_at, `${label}.observed_at`), window_start: timestamp(row.window_start, `${label}.window_start`),
    window_end: timestamp(row.window_end, `${label}.window_end`), endpoint: string(row.endpoint, `${label}.endpoint`, 2048),
    page_sha256: row.page_sha256.map((item, index) => {
      const hash = string(item, `${label}.page_sha256[${index}]`, 64);
      if (!/^[a-f0-9]{64}$/.test(hash)) throw new Error(`Malformed billing ${label}.page_sha256[${index}].`);
      return hash;
    }), rows, row_count: rowCount as number, rows_omitted: rowsOmitted,
    totals: moneyList(row.totals, `${label}.totals`), finality: string(row.finality, `${label}.finality`, 128),
    excluded_scope: row.excluded_scope === undefined ? undefined : string(row.excluded_scope, `${label}.excluded_scope`),
  };
}
export function parseBillingReportPage(value: unknown, expected: { readonly id: string; readonly source_digest: string; readonly row_count: number; readonly ordinal: number }, limit: number): BillingReportPage {
  enforceBounds(value);
  const page = object(value, 'report page');
  const header = report(page.report, 'report page.report');
  if (header.id !== expected.id || header.source_digest !== expected.source_digest || header.row_count !== expected.row_count
    || !header.rows_omitted || header.rows.length !== 0) throw new Error('Billing report page header does not match the pinned report.');
  if (!Array.isArray(page.rows) || page.rows.length > limit || page.rows.length > 100) throw new Error('Malformed billing report page.rows.');
  const rows = page.rows.map((value, index) => {
    const line = object(value, `report page.rows[${index}]`);
    const ordinal = line.ordinal;
    if (!Number.isSafeInteger(ordinal) || ordinal !== expected.ordinal + index || (ordinal as number) >= header.row_count) {
      throw new Error(`Malformed billing report page.rows[${index}].ordinal.`);
    }
    return { ordinal: ordinal as number, row: billingRow(line.row, `report page.rows[${index}].row`) };
  });
  const next_cursor = string(page.next_cursor, 'report page.next_cursor', 1024);
  const pageEnd = expected.ordinal + rows.length;
  if ((rows.length === 0 && next_cursor !== '') || (pageEnd < header.row_count && next_cursor === '') || (pageEnd >= header.row_count && next_cursor !== '')) {
    throw new Error('Billing report page cursor does not match its retained rows.');
  }
  return { report: header, rows, next_cursor };
}
function sourceView(value: unknown, index: number): BillingSourceView {
  const label = `sources[${index}]`; const row = object(value, label);
  return {
    source: source(row.source, `${label}.source`), state: string(row.state, `${label}.state`, 128), reason: string(row.reason, `${label}.reason`, 512),
    last_attempt_at: row.last_attempt_at === null ? null : timestamp(row.last_attempt_at, `${label}.last_attempt_at`),
    report: row.report === null ? null : report(row.report, `${label}.report`),
  };
}

function enforceBounds(value: unknown, depth = 0, budget = { nodes: 0, text: 0 }): void {
  if (depth > 12 || ++budget.nodes > 250_000) throw new Error('Billing summary exceeds its parsing bounds.');
  if (typeof value === 'string') {
    budget.text += value.length;
    if (value.length > MAX_TEXT || budget.text > 4_000_000) throw new Error('Billing summary exceeds its text bounds.');
  } else if (Array.isArray(value)) {
    if (value.length > MAX_ROWS) throw new Error('Billing summary exceeds its array bounds.');
    for (const item of value) enforceBounds(item, depth + 1, budget);
  } else if (typeof value === 'object' && value !== null) {
    const entries = Object.entries(value);
    if (entries.length > 20_000) throw new Error('Billing summary exceeds its object bounds.');
    for (const [key, item] of entries) {
      budget.text += key.length;
      if (budget.text > 4_000_000) throw new Error('Billing summary exceeds its text bounds.');
      enforceBounds(item, depth + 1, budget);
    }
  }
}

/** A missing optional field is a legacy host, not a fabricated empty report. */
export function parseBillingSummary(value: unknown): BillingSummary {
  enforceBounds(value);
  const row = object(value, 'summary');
  if (!Array.isArray(row.sources) || row.sources.length > 64) throw new Error('Malformed billing summary.sources.');
  return {
    as_of: timestamp(row.as_of, 'summary.as_of'), state: string(row.state, 'summary.state', 128),
    reason: string(row.reason, 'summary.reason', 512), sources: row.sources.map(sourceView),
  };
}
