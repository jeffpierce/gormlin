import { useCallback, useEffect, useRef, useState, type RefObject, type ReactElement, type ReactNode } from 'react';
import { Modal } from '../primitives/modal';
import type { UsageSummaryClient } from './usageClient';
import type { UsageSummaryView, UsageSummaryQuery } from './usageClient';
import { UsageDashboard } from './UsageDashboard';
import { SubscriptionPeriodComparison, type SubscriptionAccountChoice } from './SubscriptionPeriodComparison';
import type { SubscriptionComparisonClient } from './subscriptionClient';
import type { BillingReportPageClient } from './billingReportClient';
import type { UsageHistoryClient } from './usageHistoryClient';
import { UsageHistoryPanel } from './UsageHistoryPanel';
import { UsageLoading } from './UsageLoading';
import './usage.css';

export interface UsageDiagnosticModalProps {
  readonly client: UsageSummaryClient & SubscriptionComparisonClient & BillingReportPageClient & UsageHistoryClient;
  readonly open: boolean;
  readonly onClose: () => void;
  readonly returnFocusRef: RefObject<HTMLElement | null>;
  readonly query: UsageSummaryQuery;
  readonly ambientReply?: UsageSummaryView | null;
  readonly ambientError?: string | null;
  readonly ambientStale?: boolean;
  readonly ambientLoading?: boolean;
  readonly refreshAmbient?: () => Promise<void>;
  /** Pushed usage invalidation, independent of the selected summary scope. */
  readonly usageRefreshKey?: number;
  /** Conversation titles from the host's conversation projection, by conversation id. */
  readonly conversationTitles?: ReadonlyMap<string, string>;
  readonly contextTools?: ReactNode;
  readonly density?: 'aaa' | 'compact';
}

const messageOf = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'message' in cause ? String(cause.message) : String(cause);
const ambientScope = (query: UsageSummaryQuery): boolean =>
  query.calendar_date === 'today' && query.calendar_timezone === 'local'
    && Object.values(query.filter).every((value) => !value) && !query.cursor;

function accountOptions(...replies: readonly (UsageSummaryView | null | undefined)[]): readonly (SubscriptionAccountChoice & { readonly key: string })[] {
  const seen = new Map<string, SubscriptionAccountChoice>();
  replies.flatMap((reply) => reply?.buckets ?? []).forEach((bucket) => {
    if (bucket.account_id !== '') seen.set(`${bucket.vendor_id}\u0000${bucket.account_id}`, {
      account_id: bucket.account_id, account_label: bucket.account_label || bucket.account_id, vendor_id: bucket.vendor_id,
    });
  });
  return [...seen.entries()].map(([key, choice]) => ({ ...choice, key })).sort((a, b) => a.account_label.localeCompare(b.account_label));
}

function QueryControls({ query, reply, ambientReply, onChange }: {
  readonly query: UsageSummaryQuery; readonly reply: UsageSummaryView | null; readonly ambientReply?: UsageSummaryView | null;
  readonly onChange: (query: UsageSummaryQuery) => void;
}): ReactElement {
  const observedAccounts = useRef(new Map<string, SubscriptionAccountChoice>());
  accountOptions(ambientReply, reply).forEach((option) => observedAccounts.current.set(option.key, option));
  const options = [...observedAccounts.current].map(([key, item]) => ({ id: item.account_id, label: item.account_label, vendor: item.vendor_id, key }));
  const selectedDate = query.calendar_date === 'today' || query.calendar_date === undefined ? '' : query.calendar_date;
  const setDate = (value: string) => onChange({ ...query, calendar_date: value === '' ? 'today' : value, calendar_timezone: query.calendar_timezone ?? 'local', window_start: undefined, window_end: undefined, cursor: undefined, expected_revision: undefined });
  const setZone = (value: 'local' | 'UTC') => onChange({ ...query, calendar_timezone: value, calendar_date: query.calendar_date ?? 'today', window_start: undefined, window_end: undefined, cursor: undefined, expected_revision: undefined });
  const setAccount = (value: string) => onChange({ ...query, filter: value === '' ? { ...query.filter, account_id: undefined } : { ...query.filter, account_id: value }, cursor: undefined, expected_revision: undefined });
  return <div className="usageDiagnostic__filters" aria-label="Usage query scope">
    <label>Historical date <input type="date" value={selectedDate} onChange={(event) => setDate(event.target.value)} /></label>
    <button type="button" className="usageDiagnostic__button" onClick={() => setDate('')}>Today</button>
    <label>Calendar timezone <select value={query.calendar_timezone ?? 'local'} onChange={(event) => setZone(event.target.value as 'local' | 'UTC')}><option value="local">Host local</option><option value="UTC">UTC</option></select></label>
    <label>Account <select value={query.filter.account_id ?? ''} onChange={(event) => setAccount(event.target.value)}><option value="">All observed accounts</option>{options.map((option) => <option key={option.key} value={option.id}>{option.label} · {option.vendor} · {option.id}</option>)}</select></label>
  </div>;
}

export function UsageDiagnosticModal({ client, open, onClose, returnFocusRef, query, ambientReply = null, ambientError = null, ambientStale = false, ambientLoading = false, refreshAmbient, usageRefreshKey = 0, conversationTitles, contextTools, density = 'aaa' }: UsageDiagnosticModalProps) {
  const refreshRef = useRef<HTMLButtonElement>(null);
  const [reply, setReply] = useState<UsageSummaryView | null>(null);
  const [pageQuery, setPageQuery] = useState(query);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [queryStale, setQueryStale] = useState(false);
  const [historyRefresh, setHistoryRefresh] = useState(0);
  const replyRef = useRef<UsageSummaryView | null>(null);
  replyRef.current = reply;
  const requestGeneration = useRef(0);
  const detailInFlight = useRef(false);
  const pendingQuery = useRef<UsageSummaryQuery | null>(null);
  const openRef = useRef(open);
  openRef.current = open;
  const load = useCallback(async (nextQuery: UsageSummaryQuery) => {
    const requestId = requestGeneration.current + 1; requestGeneration.current = requestId;
    setLoading(true); setError(null); setPageQuery(nextQuery);
    if (detailInFlight.current) { pendingQuery.current = nextQuery; return; }
    detailInFlight.current = true;
    try {
      const nextReply = await client.usageSummary(nextQuery);
      if (requestGeneration.current !== requestId) return;
      if (nextReply.error) throw new Error(nextReply.error.message);
      setReply(nextReply); setQueryStale(false);
    } catch (cause: unknown) {
      if (requestGeneration.current !== requestId) return;
      setError(messageOf(cause));
      if (replyRef.current !== null) setQueryStale(true);
    } finally {
      detailInFlight.current = false;
      if (requestGeneration.current === requestId) setLoading(false);
      const pending = pendingQuery.current;
      pendingQuery.current = null;
      if (pending && openRef.current) void load(pending);
    }
  }, [client]);
  useEffect(() => {
    if (!open) return;
    setError(null); setQueryStale(false); setPageQuery(query); setReply(null);
    if (!refreshAmbient || !ambientScope(query)) void load(query);
    return () => { requestGeneration.current += 1; pendingQuery.current = null; };
  }, [load, open, query, refreshAmbient]);
  const shared = refreshAmbient !== undefined && ambientScope(pageQuery);
  const shown = shared ? ambientReply : reply;
  const busy = shared ? ambientLoading : loading;
  const shownError = shared ? ambientError : error;
  const selectedLabel = pageQuery.calendar_date && pageQuery.calendar_date !== 'today' ? pageQuery.calendar_date : 'today';
  const nextPage = shown?.next_cursor === '' ? undefined : shown?.next_cursor;
  const loadNext = () => {
    if (busy || shown === null || nextPage === undefined) return;
    const pinnedDate = shown.calendar_date === '' ? undefined : shown.calendar_date;
    const pinnedZone = shown.calendar_timezone === '' ? undefined : shown.calendar_timezone as 'local' | 'UTC';
    void load({ ...pageQuery, calendar_date: pinnedDate, calendar_timezone: pinnedZone,
      window_start: pinnedDate ? undefined : shown.window_start, window_end: pinnedDate ? undefined : shown.window_end,
      cursor: nextPage, expected_revision: undefined });
  };
  const onScopeChange = (nextQuery: UsageSummaryQuery) => {
    requestGeneration.current += 1; pendingQuery.current = null;
    setReply(null); setQueryStale(false); setError(null); setPageQuery(nextQuery);
    if (refreshAmbient && ambientScope(nextQuery)) { setLoading(false); void refreshAmbient(); }
    else void load(nextQuery);
  };
  const refresh = () => {
    setHistoryRefresh((value) => value + 1);
    if (shared) void refreshAmbient?.();
    else void load({ ...pageQuery, cursor: undefined, expected_revision: undefined });
  };
  const scopeNotice = (!shared && queryStale) || (shared && ambientStale)
    ? `This scope is stale; showing its last observed values from ${shown?.as_of ?? 'a time the host did not report'}.` : null;
  const comparisonAccounts = accountOptions(ambientReply, shown);
  return <Modal open={open} onClose={onClose} title="Token usage" returnFocusRef={returnFocusRef} initialFocusRef={refreshRef} className="usage-modal" data-density={density}
    headerActions={<><span className="usageDiagnostic__updated">{shown ? `Updated ${new Date(shown.as_of).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}` : 'No observation yet'}</span>
      <button ref={refreshRef} type="button" className="usageDiagnostic__button usageDiagnostic__refresh" aria-busy={busy} aria-disabled={busy || undefined} onClick={busy ? undefined : refresh}><svg width="14" height="14" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M13.65 2.35A8 8 0 1 0 15 8h-2a6 6 0 1 1-1.05-3.38L10 6h5V1l-1.35 1.35z" /></svg>{busy ? 'Refreshing…' : 'Refresh'}</button></>}>
    <div className="usageDiagnostic">
      <div className="usageDiagnostic__results">
        {scopeNotice !== null ? <p className="usageDiagnostic__stale" role="status">{scopeNotice}</p> : null}
        {shown === null && shownError === null ? <UsageLoading /> : null}
        {shownError !== null ? <p className="usageDiagnostic__error" role="alert">Usage query failed: {shownError}</p> : null}
        <div aria-busy={busy}>
          {shown !== null && !shown.error ? <UsageDashboard reply={shown} selectedDateLabel={selectedLabel} billingReportClient={client} /> : null}
        </div>
      </div>
      {open ? <UsageHistoryPanel client={client} refreshKey={`${usageRefreshKey}:${historyRefresh}:${shown?.as_of ?? ""}`} titles={conversationTitles} /> : null}
      {contextTools}
      {shown !== null && !shown.error ? <SubscriptionPeriodComparison client={client} accounts={comparisonAccounts} /> : null}
      <details className="usageDiagnostic__query">
        <summary>Scope: {selectedLabel} | {pageQuery.calendar_timezone ?? 'local'}{pageQuery.filter.account_id ? ` | account ${pageQuery.filter.account_id}` : ' | all accounts'}</summary>
        <QueryControls query={pageQuery} reply={reply} ambientReply={ambientReply} onChange={onScopeChange} />
        <p className="usageDiagnostic__notice">The composer shows Today in host local time. These controls change only the detail scope. Each evidence page refreshes totals; Refresh returns to the newest evidence.</p>
      </details>
      {shown !== null && !shown.error && nextPage !== undefined ? <button type="button" className="usageDiagnostic__button" onClick={busy ? undefined : loadNext} aria-disabled={busy || undefined}>Load next evidence page</button> : null}
    </div>
  </Modal>;
}

export default UsageDiagnosticModal;
