import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import type { BillingReport, BillingReportLine } from '../bridge/generated/usage.gen';
import type { BillingReportPageClient } from './billingReportClient';

interface Plan { readonly cursor?: string; readonly ordinal: number; }
const detail = (error: unknown): string => typeof error === 'object' && error !== null && 'message' in error ? String(error.message) : 'Billing report page unavailable.';

export function BillingLineItems({ report, client, parentOpen }: {
  readonly report: BillingReport; readonly client: BillingReportPageClient; readonly parentOpen: boolean;
}): ReactElement {
  const [expanded, setExpanded] = useState(false);
  const [rows, setRows] = useState<readonly BillingReportLine[]>([]);
  const [nextCursor, setNextCursor] = useState('');
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [retryPlan, setRetryPlan] = useState<Plan | null>(null);
  const active = useRef(false);
  const generation = useRef(0);
  const inFlight = useRef(false);
  const running = useRef<Plan | null>(null);
  const resume = useRef<Plan | null>(null);
  const queued = useRef<Plan | null>(null);
  const rowsRef = useRef(rows); rowsRef.current = rows;
  const retryRef = useRef(retryPlan); retryRef.current = retryPlan;
  const executeRef = useRef<(plan: Plan) => void>(() => undefined);

  const execute = useCallback((plan: Plan) => {
    if (!active.current) return;
    if (inFlight.current) { queued.current = plan; return; }
    inFlight.current = true; running.current = plan;
    const requestID = ++generation.current;
    setLoading(true); setFailure(null); setRetryPlan(null);
    void client.billingReportPage({ report_id: report.id, limit: 50, ...(plan.cursor ? { cursor: plan.cursor } : {}) }, {
      source_digest: report.source_digest, row_count: report.row_count, ordinal: plan.ordinal,
    }).then((page) => {
      if (generation.current !== requestID || !active.current) return;
      setRows((current) => plan.ordinal === 0 ? page.rows : [...current, ...page.rows]);
      setNextCursor(page.next_cursor); setFailure(null); resume.current = null;
    }).catch((error: unknown) => {
      if (generation.current !== requestID || !active.current) return;
      setFailure(detail(error)); setRetryPlan(plan);
    }).finally(() => {
      inFlight.current = false; running.current = null;
      if (generation.current === requestID && active.current) setLoading(false);
      const next = queued.current; queued.current = null;
      if (next && active.current) executeRef.current(next);
    });
  }, [client, report]);
  executeRef.current = execute;

  useEffect(() => {
    active.current = parentOpen && expanded;
    if (!active.current) {
      generation.current += 1;
      if (inFlight.current) resume.current = running.current;
      queued.current = null; setLoading(false);
      return;
    }
    const plan = resume.current ?? (rowsRef.current.length === 0 && retryRef.current === null ? { ordinal: 0 } : null);
    if (plan) { resume.current = null; executeRef.current(plan); }
  }, [parentOpen, expanded]);
  useEffect(() => () => {
    active.current = false; generation.current += 1; queued.current = null;
  }, []);

  const loadNext = () => {
    if (nextCursor && !loading) execute({ cursor: nextCursor, ordinal: rows.length });
  };
  const retry = () => { if (retryPlan && !loading) execute(retryPlan); };
  return <details className="usageDashboard__billingLines" onToggle={(event) => setExpanded(event.currentTarget.open)}>
    <summary>Line items · {report.row_count} retained</summary>
    {loading ? <p aria-live="polite">Loading line items…</p> : null}
    {failure ? <p role="alert">{failure}</p> : null}
    {retryPlan ? <button type="button" className="usageDiagnostic__button" onClick={retry} disabled={loading}>Retry line items</button> : null}
    {rows.length ? <ol className="usageDashboard__billingLineList" start={rows[0].ordinal + 1}>{rows.map((line) => <li key={line.ordinal} value={line.ordinal + 1}>
      <dl className="usageDashboard__bucketFields"><div><dt>Amount</dt><dd>{line.row.money.amount} {line.row.money.currency}</dd></div>
        <div><dt>UTC bounds</dt><dd><code>{line.row.window_start} → {line.row.window_end}</code></dd></div>
        {Object.entries(line.row.dimensions).map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
    </li>)}</ol> : !loading && !failure ? <p>No retained line items.</p> : null}
    {nextCursor ? <button type="button" className="usageDiagnostic__button" onClick={loadNext} disabled={loading}>Load next page</button> : null}
  </details>;
}
