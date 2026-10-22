import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { SubscriptionComparisonClient } from './subscriptionComparisonWire';
import type { SubscriptionChargeEvidence, SubscriptionPeriodComparisonReply } from './subscriptionComparisonWire';

export interface SubscriptionAccountChoice { readonly account_id: string; readonly account_label: string; readonly vendor_id: string; }

function sourceSupported(vendor: string): boolean {
  return vendor === 'VENDOR-OPENAI' || vendor === 'VENDOR-ANTHROPIC';
}

function commandID(): string {
  if (!globalThis.crypto?.randomUUID) throw new Error('This host cannot create an idempotent charge-evidence command ID.');
  return globalThis.crypto.randomUUID();
}

function exactScope(accountKey: string, start: string, end: string) {
  const separator = accountKey.indexOf('\u0000');
  if (separator < 0 || !start || !end || end <= start) return null;
  const startAt = new Date(`${start}T00:00:00Z`);
  const endAt = new Date(`${end}T00:00:00Z`);
  if (!Number.isFinite(startAt.valueOf()) || !Number.isFinite(endAt.valueOf())) return null;
  return {
    account_id: accountKey.slice(separator + 1), vendor_id: accountKey.slice(0, separator),
    period_start: startAt.toISOString(), period_end: endAt.toISOString(),
  };
}

function numberText(value: number | null): string { return value === null ? 'unknown' : value.toLocaleString(); }

function utcTimestamp(value: string): string {
  const timestamp = new Date(value);
  return Number.isFinite(timestamp.valueOf()) ? timestamp.toISOString() : value;
}

function ChargeUnavailable({ result }: { readonly result: SubscriptionPeriodComparisonReply }): ReactElement {
  const reason = result.charge_evidence_reason;
  const exactScope = `${result.vendor_id} account ${result.account_id}, UTC ${utcTimestamp(result.period_start)} to ${utcTimestamp(result.period_end)} (end exclusive)`;
  const explanation = reason === 'no_fixed_charge_evidence_for_exact_account_period'
    ? `No fixed subscription charge has been recorded for this exact ${exactScope}.`
    : `Gormlin could not confirm fixed-charge evidence for this exact ${exactScope}.`;

  return <>
    <p>{explanation}</p>
    {reason && <details>
      <summary>Technical reason</summary>
      <code>{reason}</code>
    </details>}
  </>;
}

function EvidenceHistory({ evidence, selected, onSelect }: {
  readonly evidence: readonly SubscriptionChargeEvidence[]; readonly selected: string;
  readonly onSelect: (id: string) => void;
}): ReactElement {
  return <section className="subscriptionCompare__history" aria-label="Immutable fixed-charge evidence history">
    <h4>Recorded charge evidence</h4>
    {evidence.length === 0 ? <p>No charge evidence is recorded for this exact period.</p> : evidence.map((item) => (
      <article key={item.evidence_id}>
        <label><input type="radio" name="subscription-charge-revision" checked={selected === item.evidence_id} onChange={() => onSelect(item.evidence_id)} />
          Correction target · <strong>{item.amount} {item.currency}</strong></label>
        <dl>
          <div><dt>Evidence ID</dt><dd><code>{item.evidence_id}</code></dd></div>
          <div><dt>Evidence source</dt><dd>{item.evidence_source}</dd></div>
          <div><dt>Recorded</dt><dd>{new Date(item.recorded_at).toLocaleString()} · operator <code>{item.recorded_by_principal}</code></dd></div>
          <div><dt>Command</dt><dd><code>{item.command_id}</code></dd></div>
          <div><dt>Supersedes</dt><dd>{item.supersedes_evidence_id ? <code>{item.supersedes_evidence_id}</code> : 'original evidence revision'}</dd></div>
        </dl>
      </article>
    ))}
  </section>;
}

function ComparisonResult({ result }: { readonly result: SubscriptionPeriodComparisonReply }): ReactElement {
  return <section className="subscriptionCompare__result" aria-label="Subscription period comparison">
    <h4>Observed usage and known fixed charge</h4>
    <p>
      Local ledger scan {result.local_usage_scan_complete ? 'completed' : 'incomplete'} at {new Date(result.usage_captured_at).toLocaleString()} (usage revision {result.usage_revision}).
      {' '}{result.local_observation_limitation}
    </p>
    <p>{result.observed_attempts.toLocaleString()} matching local attempt(s): {result.complete_attempts} complete, {result.partial_attempts} partial, {result.unknown_attempts} unknown, {result.historical_attempts} historical.</p>
    {result.mismatched_vendor_attempts > 0 && <p>Excluded {result.mismatched_vendor_attempts} account row(s) whose recorded vendor did not match the selected provider.</p>}
    {result.mismatched_account_attempts > 0 && <p>Excluded {result.mismatched_account_attempts} row(s) whose retained selected account disagreed with the exact requested account.</p>}
    <dl>
      <div><dt>Known total tokens</dt><dd>{numberText(result.counters.total_tokens)}</dd></div>
      <div><dt>Input</dt><dd>{numberText(result.counters.input_tokens)} · cache read {numberText(result.counters.cache_read_tokens)} · cache write {numberText(result.counters.cache_write_tokens)}</dd></div>
      <div><dt>Output</dt><dd>{numberText(result.counters.output_tokens)} · reasoning subset {numberText(result.counters.reasoning_tokens)}</dd></div>
    </dl>
    <h5>Counterfactual API-equivalent value</h5>
    <p>{result.api_equivalent_attempts.toLocaleString()} locally observed subscription attempt(s) were eligible for API-equivalent valuation; {result.api_equivalent_unknown_attempts.toLocaleString()} lack any known priced amount. Values below are known subtotals, not actual charges.</p>
    {result.api_equivalent_by_currency.length === 0
      ? <p>No priced API-equivalent subtotal is available.</p>
      : <ul>{result.api_equivalent_by_currency.map((item) => (
        <li key={`${item.currency}-${item.service_tier}-${item.service_tier_basis}`}>
          <strong>{item.known_subtotal} {item.currency}</strong> known subtotal · {item.priced_attempts} attempt(s) priced in part or full.
          <p>Counterfactual tier: {item.service_tier || 'unspecified'} ({item.service_tier_basis || 'basis unavailable'}).</p>
          <p>Exact retained pricing snapshot(s): {item.pricing_snapshot_ids.map((id) => <code key={id}>{id} </code>)}</p>
          <p>{item.complete_amount_attempts} complete amounts · {item.partial_amount_attempts} partial amounts · {item.unknown_amount_attempts} unknown amounts.</p>
        </li>
      ))}</ul>}
    <h5>Actual fixed subscription charge</h5>
    {result.charge_evidence
      ? <p><strong>{result.charge_evidence.amount} {result.charge_evidence.currency}</strong> · operator-entered evidence <code>{result.charge_evidence.evidence_id}</code> · {result.charge_evidence.evidence_source}</p>
      : <ChargeUnavailable result={result} />}
  </section>;
}

export function SubscriptionPeriodComparison({ client, accounts }: {
  readonly client: SubscriptionComparisonClient;
  readonly accounts: readonly SubscriptionAccountChoice[];
}): ReactElement {
  const [account, setAccount] = useState('');
  const [start, setStart] = useState('');
  const [end, setEnd] = useState('');
  const [amount, setAmount] = useState('');
  const [currency, setCurrency] = useState('');
  const [evidenceSource, setEvidenceSource] = useState('');
  const [history, setHistory] = useState<readonly SubscriptionChargeEvidence[] | null>(null);
  const [historyCursor, setHistoryCursor] = useState('');
  const [loadingHistory, setLoadingHistory] = useState(false);
  const [correctionTarget, setCorrectionTarget] = useState('');
  const [result, setResult] = useState<SubscriptionPeriodComparisonReply | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');
  const requestEpoch = useRef(0);
  const commandIDs = useRef(new Map<string, string>());
  const scope = exactScope(account, start, end);
  const availableAccounts = accounts.filter((item) => sourceSupported(item.vendor_id));

  const resetScopeResults = (): void => {
    requestEpoch.current += 1;
    setHistory(null); setHistoryCursor(''); setResult(null); setCorrectionTarget(''); setError(''); setBusy('');
  };
  useEffect(() => () => { requestEpoch.current += 1; }, []);

  const readScope = async (): Promise<void> => {
    if (!scope) return;
    const epoch = ++requestEpoch.current;
    setBusy('Reading charge history and observed period usage…'); setError('');
    try {
      const [historyReply, comparison] = await Promise.all([
        client.subscriptionChargeHistory(scope), client.compareSubscriptionPeriod(scope),
      ]);
      if (requestEpoch.current !== epoch) return;
      setHistory(historyReply.evidence); setHistoryCursor(historyReply.next_cursor ?? ''); setResult(comparison);
    } catch (cause) {
      if (requestEpoch.current === epoch) setError(cause instanceof Error ? cause.message : 'Period comparison could not be read.');
    } finally {
      if (requestEpoch.current === epoch) setBusy('');
    }
  };

  const loadMoreHistory = async (): Promise<void> => {
    if (!scope || !historyCursor || loadingHistory) return;
    const epoch = requestEpoch.current;
    setLoadingHistory(true); setError('');
    try {
      const page = await client.subscriptionChargeHistory(scope, historyCursor);
      if (requestEpoch.current !== epoch) return;
      setHistory((current) => {
        const rows = current ?? [];
        const known = new Set(rows.map((item) => item.evidence_id));
        return [...rows, ...page.evidence.filter((item) => !known.has(item.evidence_id))];
      });
      setHistoryCursor(page.next_cursor ?? '');
    } catch (cause) {
      if (requestEpoch.current === epoch) setError(cause instanceof Error ? cause.message : 'More charge history could not be read.');
    } finally {
      if (requestEpoch.current === epoch) setLoadingHistory(false);
    }
  };

  const recordCharge = async (): Promise<void> => {
    if (!scope || !/^(0|[1-9]\d*)(?:\.\d+)?$/.test(amount) || !/^[A-Z]{3}$/.test(currency) || !evidenceSource.trim()) return;
    const input = { ...scope, amount, currency, evidence_source: evidenceSource.trim(),
      ...(correctionTarget ? { supersedes_evidence_id: correctionTarget } : {}) };
    const key = JSON.stringify(input);
    let id = commandIDs.current.get(key);
    try {
      if (!id) { id = commandID(); commandIDs.current.set(key, id); }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Charge evidence command could not be identified.');
      return;
    }
    const epoch = ++requestEpoch.current;
    setBusy('Recording fixed-charge evidence…'); setError('');
    try {
      await client.recordSubscriptionCharge({ ...input, command_id: id });
      if (requestEpoch.current !== epoch) return;
      await readScope();
    } catch (cause) {
      if (requestEpoch.current === epoch) setError(cause instanceof Error ? cause.message : 'Charge evidence could not be recorded.');
    } finally {
      if (requestEpoch.current === epoch) setBusy('');
    }
  };

  return <details className="subscriptionCompare" onToggle={(event) => { if (!event.currentTarget.open) resetScopeResults(); }}>
    <summary>Subscription period comparison</summary>
    <p>Compare a known fixed charge with API-equivalent value for locally observed attempts in the same explicit account and UTC billing period. Local observations do not establish all provider account usage, and this view does not claim savings.</p>
    <div className="subscriptionCompare__fields">
      <label>Configured account <select value={account} onChange={(event) => { resetScopeResults(); setAccount(event.target.value); }}>
        <option value="">Choose an observed account</option>
        {availableAccounts.map((item) => {
          const key = `${item.vendor_id}\u0000${item.account_id}`;
          return <option key={key} value={key}>{item.account_label || item.account_id} · {item.vendor_id} · {item.account_id}</option>;
        })}
      </select></label>
      <label>Billing period starts (UTC) <input type="date" value={start} onChange={(event) => { resetScopeResults(); setStart(event.target.value); }} /></label>
      <label>Billing period ends (UTC, exclusive) <input type="date" value={end} onChange={(event) => { resetScopeResults(); setEnd(event.target.value); }} /></label>
    </div>
    {availableAccounts.length === 0 && <p>No supported OpenAI or Anthropic account has been observed in the current usage profile.</p>}
    <button type="button" onClick={() => void readScope()} disabled={!scope || busy !== ''}>Compare this period</button>
    <section className="subscriptionCompare__entry" aria-label="Enter known fixed subscription charge">
      <h4>Record a known fixed charge</h4>
      <p>Enter the amount shown by the provider or a statement. This is immutable operator-entered evidence; Gormlin does not infer or seed a subscription price.</p>
      <div className="subscriptionCompare__fields">
        <label>Charge amount <input inputMode="decimal" value={amount} onChange={(event) => setAmount(event.target.value)} /></label>
        <label>Currency (ISO 4217) <input maxLength={3} value={currency} onChange={(event) => setCurrency(event.target.value.toUpperCase())} /></label>
        <label>Provider statement or evidence reference <input value={evidenceSource} onChange={(event) => setEvidenceSource(event.target.value)} /></label>
      </div>
      <button type="button" onClick={() => void recordCharge()} disabled={!scope || !/^(0|[1-9]\d*)(?:\.\d+)?$/.test(amount) || !/^[A-Z]{3}$/.test(currency) || !evidenceSource.trim() || busy !== ''}>
        {correctionTarget ? 'Record corrected charge evidence' : 'Record fixed-charge evidence'}
      </button>
    </section>
    {error && <p role="alert">{error}</p>}
    {busy && <p role="status">{busy}</p>}
    {history && <EvidenceHistory evidence={history} selected={correctionTarget} onSelect={setCorrectionTarget} />}
    {historyCursor && <button type="button" onClick={() => void loadMoreHistory()} disabled={loadingHistory || busy !== ''}>
      {loadingHistory ? 'Loading charge history…' : 'Load more charge history'}
    </button>}
    {result && <ComparisonResult result={result} />}
  </details>;
}
