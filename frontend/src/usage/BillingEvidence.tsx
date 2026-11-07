import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BillingReportPageClient } from './billingReportClient';
import type { BillingSourceView, BillingSummary } from '../bridge/generated/usage.gen';
import { BillingLineItems } from './BillingLineItems';

const absent = 'no totals reported';
function utc(value: string): string {
  const instant = new Date(value);
  return Number.isNaN(instant.valueOf()) ? value : instant.toISOString();
}
function identity(source: BillingSourceView['source'], prefix = ''): ReactElement[] {
  const fields: [string, string][] = [
    [`${prefix}Source ID`, source.id], [`${prefix}Label`, source.label], [`${prefix}Vendor`, source.vendor_id],
  ];
  if (source.organization_id) fields.push([`${prefix}Organization`, source.organization_id]);
  if (source.project_ids?.length) fields.push([`${prefix}Project IDs`, source.project_ids.join(', ')]);
  if (source.api_key_ids?.length) fields.push([`${prefix}API key IDs`, source.api_key_ids.join(', ')]);
  if (source.workspace_ids?.length) fields.push([`${prefix}Workspace IDs`, source.workspace_ids.join(', ')]);
  return fields.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>);
}

function Report({ source, client }: { readonly source: BillingSourceView; readonly client?: BillingReportPageClient }): ReactElement {
  const incoming = source.report;
  const [report, setReport] = useState(incoming);
  const [parentOpen, setParentOpen] = useState(false);
  const summary = useRef<HTMLElement>(null);
  useEffect(() => { if (report === null && incoming !== null) setReport(incoming); }, [incoming, report]);
  const loadLatest = () => { if (incoming) { setReport(incoming); summary.current?.focus(); } };
  return <details className="usageDashboard__billingSource" onToggle={(event) => { if (event.target === event.currentTarget) setParentOpen(event.currentTarget.open); }}>
    <summary ref={summary}>{source.source.label || source.source.id} · {source.state}</summary>
    <dl className="usageDashboard__bucketFields">
      {identity(source.source)}
      <div><dt>Source state</dt><dd>{source.state}{source.reason ? ` · ${source.reason}` : ''}</dd></div>
      {source.last_attempt_at && <div><dt>Last attempt</dt><dd>{utc(source.last_attempt_at)}</dd></div>}
      {report && <>
        {identity(report.source, 'Report ')}
        {report.observed_organization_id && <div><dt>Observed organization</dt><dd>{report.observed_organization_id}</dd></div>}
        {report.organization_sha256 && <div><dt>Organization SHA-256</dt><dd><code>{report.organization_sha256}</code></dd></div>}
        <div><dt>Report</dt><dd><code>{report.id}</code>{report.previous_report_id ? <> · revised from <code>{report.previous_report_id}</code></> : null}</dd></div>
        <div><dt>Observed</dt><dd>{utc(report.observed_at)}</dd></div>
        <div><dt>Provider UTC bounds</dt><dd><code>{utc(report.window_start)} → {utc(report.window_end)}</code></dd></div>
        <div><dt>Report totals</dt><dd>{report.totals.length ? report.totals.map((total, index) => <span key={`${total.currency}:${index}`}>{index ? ' · ' : ''}{total.amount} {total.currency}</span>) : absent}</dd></div>
        <div><dt>Line items</dt><dd>{report.row_count} retained</dd></div>
        <div><dt>Finality</dt><dd>{report.finality}</dd></div>
        {report.excluded_scope ? <div><dt>Excluded scope</dt><dd>{report.excluded_scope}</dd></div> : null}
      </>}
      {!report && <div><dt>Report</dt><dd>unavailable</dd></div>}
    </dl>
    {report && client ? <BillingLineItems key={report.id} report={report} client={client} parentOpen={parentOpen} /> : null}
    {incoming && report && incoming.id !== report.id ? <button type="button" className="usageDiagnostic__button" onClick={loadLatest}>Load latest report</button> : null}
  </details>;
}

export function billingCostText(billing: BillingSummary | undefined): string {
  return billing?.reason === 'no_billing_evidence_source'
    ? 'unavailable (no billing evidence source)'
    : 'unavailable';
}

/** Kept inside the existing accounting disclosure; these reports never fill usage cost cells. */
export function BillingEvidence({ billing, client }: { readonly billing?: BillingSummary; readonly client?: BillingReportPageClient }): ReactElement | null {
  if (!billing || billing.sources.length === 0) return null;
  return <details className="usageDashboard__billingEvidence">
    <summary>Provider billing reports</summary>
    <dl className="usageDashboard__bucketFields">
      <div><dt>Observed</dt><dd>{utc(billing.as_of)}</dd></div>
      <div><dt>Summary state</dt><dd>{billing.state}{billing.reason ? ` · ${billing.reason}` : ''}</dd></div>
    </dl>
    {billing.sources.map((source, index) => <Report key={`${source.source.id}:${index}`} source={source} client={client} />)}
  </details>;
}
