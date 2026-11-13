import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import { newJobCommandId } from '../bridge/jobsClient';
import type { JobAction, JobOutputCoverage, JobOutputPage, JobRecord, JobStatus, JobTarget } from '../bridge/generated/jobs.gen';
import { JobGoalTag } from './JobGoalTag';
import { deliveryText, waiterText } from './jobForegroundText';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { reasonText } from '../control-plane/reasonText';
import './jobs.css';

const MAX_RENDERED_CHARS = 256 * 1024;
const MAX_SOURCE_CHARS = 128 * 1024;
type SourceText = Readonly<Record<string, string>>;
const targetKey = (target: JobTarget): string => `${target.job_id}/${target.job_attempt_id}`;
const displayId = (value: string): string => value.length > 18 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value;
const textValue = (value: unknown): string => typeof value === 'string' && value.length > 0 ? value : 'not observed';
const messageOf = (error: unknown): string => {
  if (typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string') return error.message;
  return error instanceof Error ? error.message : 'The jobs query failed.';
};
function statusState(job: JobRecord): PresentationState {
  if (job.state === 'running') return stateFor('running'); if (job.state === 'accepted') return stateFor('accepted'); if (job.state === 'starting') return stateFor('creating');
  if (job.outcome === 'succeeded') return stateFor('completed'); if (job.outcome === 'cancelled') return stateFor('cancelled'); if (job.outcome === 'failed') return stateFor('failed'); return job.outcome === 'interrupted' ? stateFor('interrupted') : stateFor('unavailable');
}
function commandLabel(job: JobRecord): string { return job.command?.command || job.command?.executable || 'Command details unavailable'; }
function decodeBase64(value: string): Uint8Array { const binary = atob(value); const bytes = new Uint8Array(binary.length); for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index); return bytes; }
function appendBounded(previous: SourceText, source: string, addition: string): { value: SourceText; clipped: boolean } {
  if (addition.length === 0) return { value: previous, clipped: false };
  const next: Record<string, string> = { ...previous, [source]: `${previous[source] || ''}${addition}` }; let clipped = false;
  if (next[source].length > MAX_SOURCE_CHARS) { next[source] = next[source].slice(-MAX_SOURCE_CHARS); clipped = true; }
  let total = Object.values(next).reduce((sum, value) => sum + value.length, 0);
  if (total > MAX_RENDERED_CHARS) for (const key of Object.keys(next)) { if (total <= MAX_RENDERED_CHARS) break; const remove = Math.min(next[key].length, total - MAX_RENDERED_CHARS); const keep = next[key].length - remove; next[key] = keep === 0 ? '' : next[key].slice(-keep); total -= remove; clipped = true; }
  return { value: next, clipped };
}
function actionKind(action: JobAction): string { const value = action.receipt.action; return typeof value === 'string' && value.length > 0 ? value : 'cancel'; }
function actionMessage(action: JobAction): string {
  const reason = action.reason_code ? ` (${action.reason_code})` : '';
  if (actionKind(action) === 'detach') switch (action.state) { case 'detached': return `Detach completed; foreground waiter transferred to retained work.${reason}`; case 'completed_before_detach': return `Job completed before detach; no waiter transfer was needed.${reason}`; case 'admitted': return `Detach admitted; waiter transfer is still being observed.${reason}`; default: return `Detach state: ${action.state}${reason}.`; }
  if (actionKind(action) !== 'cancel') return `Action ${actionKind(action)} state: ${action.state}${reason}.`;
  switch (action.state) { case 'admitted': return `Cancellation admitted; process stop is still being observed.${reason}`; case 'termination_requested': return `Termination requested; process stop is still being observed.${reason}`; case 'observed_stopped': return `Process stop observed.${reason}`; case 'completed_before_cancel': return `Command completed before cancellation.${reason}`; case 'failed': return `Cancellation failed${reason}.`; case 'interrupted': return `Job was interrupted; cancellation effect was not observed${reason}.`; case 'unavailable': return `No owned process was available to cancel${reason}.`; default: return `Cancellation state: ${action.state}${reason}.`; }
}
function actionHeading(action: JobAction): string { return actionKind(action) === 'detach' ? 'Latest detach action' : actionKind(action) === 'cancel' ? 'Latest cancellation action' : `Latest ${actionKind(action)} action`; }
function producerValue(job: JobRecord, name: keyof JobRecord['producer']): string { return textValue(job.producer?.[name]); }

function JobsOutput({ page, coverage, sourceText, clipped, busy, canQuery, hasMore, onMore, onReload }: { page: JobOutputPage | null; coverage: JobOutputCoverage | null; sourceText: SourceText; clipped: boolean; busy: boolean; canQuery: boolean; hasMore: boolean; onMore: () => void; onReload: () => void }): ReactElement {
  const sources = Object.entries(sourceText);
  return <section className="jobs__output" aria-labelledby="jobs-output-heading"><div className="jobs__section-heading" id="jobs-output-heading">Output</div>
    {sources.length === 0 ? <p className="jobs__muted">{canQuery ? 'No retained output in the current page.' : 'Output is not available from the host yet.'}</p> : sources.map(([source, text]) => <div className="jobs__output-source" key={source}><h3>{source}</h3><pre className="jobs__output-text" aria-label={`${source} command output`}>{text}</pre></div>)}
    {clipped ? <p className="jobs__tail" role="status">Rendered output is clipped to a bounded recent view.</p> : null}
    {coverage ? <dl className="jobs__coverage"><div><dt>Retained</dt><dd>{coverage.retained_bytes} bytes</dd></div><div><dt>Dropped</dt><dd>{coverage.dropped_bytes} bytes</dd></div><div><dt>Drain</dt><dd>{coverage.drain_complete ? 'complete' : 'incomplete'}</dd></div><div><dt>Tail</dt><dd>{coverage.unobserved_tail ? 'incomplete' : 'observed'}</dd></div></dl> : null}
    {coverage?.loss_reasons?.length ? <p className="jobs__tail">Coverage reasons: {coverage.loss_reasons.join(', ')}</p> : null}{coverage?.unobserved_tail ? <p className="jobs__tail" role="status">Output has an incomplete tail.</p> : null}
    <div className="jobs__output-actions"><button type="button" className="jobs__load-more" disabled={!canQuery || busy} onClick={onReload}>Reload output view</button>{hasMore ? <button type="button" className="jobs__load-more" disabled={busy} onClick={onMore}>Load more output</button> : null}</div>
    {page === null ? null : <span className="jobs__sr-only">Output cursor {page.next_cursor}.</span>}
  </section>;
}

export interface JobsPanelProps { readonly client: HostClient | undefined; }

/** The command reader and its exact action state are owned by the shell, so the
 * Admin-only view can unmount while another stage is open without dropping a
 * selected attempt, output cursor, pending cancellation, or retained receipt. */
export function useJobsPanel(client: HostClient | undefined): ReactElement {
  const [jobs, setJobs] = useState<readonly JobRecord[]>([]); const [selected, setSelected] = useState<JobTarget | null>(null); const [status, setStatus] = useState<JobStatus | null>(null); const [output, setOutput] = useState<JobOutputPage | null>(null);
  const [sourceText, setSourceText] = useState<SourceText>({}); const [outputCoverage, setOutputCoverage] = useState<JobOutputCoverage | null>(null); const [outputHasMore, setOutputHasMore] = useState(false); const [outputClipped, setOutputClipped] = useState(false);
  const [nextCursor, setNextCursor] = useState<string | undefined>(); const [pageCursor, setPageCursor] = useState<string | undefined>(); const [pageHistory, setPageHistory] = useState<readonly (string | undefined)[]>([]); const [listLoaded, setListLoaded] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null); const [listError, setListError] = useState<string | null>(null); const [cancelError, setCancelError] = useState<string | null>(null); const error = [listError, detailError, cancelError].filter(Boolean).join(' '); const [notice, setNotice] = useState<string | null>(null); const [busy, setBusy] = useState(false); const [listBusy, setListBusy] = useState(false); const [pendingCancel, setPendingCancel] = useState<string | null>(null);
  const cancelBusyRef = useRef(new Set<string>()); const mountedRef = useRef(false); const selectedRef = useRef<JobTarget | null>(null); const generationRef = useRef(0); const listBusyRef = useRef(false); const detailBusyRef = useRef(false); const pageCursorRef = useRef<string | undefined>(); const pageHistoryRef = useRef<readonly (string | undefined)[]>([]); const outputCursorRef = useRef(0); const decoderRef = useRef(new Map<string, TextDecoder>()); const sourceTextRef = useRef<SourceText>({}); const clippedRef = useRef(false); const cancelIds = useRef(new Map<string, { revision: number; commandId: string }>());
  useEffect(() => { mountedRef.current = true; return () => { mountedRef.current = false; generationRef.current += 1; }; }, []);
  const isCurrent = useCallback((target: JobTarget, generation: number): boolean => mountedRef.current && generationRef.current === generation && selectedRef.current !== null && targetKey(selectedRef.current) === targetKey(target), []);
  const resetOutput = useCallback(() => { outputCursorRef.current = 0; decoderRef.current = new Map(); sourceTextRef.current = {}; clippedRef.current = false; setOutput(null); setSourceText({}); setOutputCoverage(null); setOutputHasMore(false); setOutputClipped(false); }, []);
  const selectTarget = useCallback((job: JobRecord): void => { const target = { job_id: job.job_id, job_attempt_id: job.job_attempt_id }; generationRef.current += 1; selectedRef.current = target; setSelected(target); setStatus(null); setNotice(null); setDetailError(null); setCancelError(null); resetOutput(); }, [resetOutput]);

  const loadList = useCallback(async (cursor: string | undefined, history: readonly (string | undefined)[], background = false): Promise<void> => {
    if (client === undefined || listBusyRef.current || !mountedRef.current) return; listBusyRef.current = true; setListBusy(true);
    try { const page = await client.jobsList({ limit: 50, ...(cursor === undefined ? {} : { cursor }) }); if (!mountedRef.current) return; pageCursorRef.current = cursor; pageHistoryRef.current = history; setPageCursor(cursor); setPageHistory(history); setJobs(page.jobs); setNextCursor(page.next_cursor || undefined); setListError(null); setListLoaded(true); if (selectedRef.current === null && page.jobs[0]) selectTarget(page.jobs[0]); }
    catch (cause: unknown) { /* A failed background poll keeps the last observed list and shows nothing; the bridge already logged the cause. */ if (!background && mountedRef.current) { setListError(messageOf(cause)); setListLoaded(true); } } finally { listBusyRef.current = false; if (mountedRef.current) setListBusy(false); }
  }, [client, selectTarget]);
  const refreshList = useCallback(() => loadList(pageCursorRef.current, pageHistoryRef.current, true), [loadList]);
  const appendOutput = useCallback((page: JobOutputPage, cursor: number): void => {
    if (page.next_cursor <= cursor) {
      let finalText = sourceTextRef.current; let finalClipped = clippedRef.current;
      if (!page.has_more && !page.coverage.unobserved_tail) for (const [source, decoder] of decoderRef.current.entries()) { const result = appendBounded(finalText, source, decoder.decode()); finalText = result.value; finalClipped = finalClipped || result.clipped; }
      sourceTextRef.current = finalText; clippedRef.current = finalClipped; setOutput(page); setOutputCoverage(page.coverage); setSourceText(finalText); setOutputClipped(finalClipped); setOutputHasMore(false); return;
    }
    let nextText = sourceTextRef.current; let clipped = clippedRef.current; let decoders = decoderRef.current;
    for (const part of page.parts) { if (part.gap) { const result = appendBounded(nextText, 'coverage', `\n[output gap: ${part.gap_reason || 'bytes not retained'}]\n`); nextText = result.value; clipped = clipped || result.clipped; decoders = new Map(); decoderRef.current = decoders; continue; } if (!part.data_base64) continue; const source = part.source || 'output'; const decoder = decoders.get(source) || new TextDecoder('utf-8'); decoders.set(source, decoder); const result = appendBounded(nextText, source, decoder.decode(decodeBase64(part.data_base64), { stream: true })); nextText = result.value; clipped = clipped || result.clipped; }
    if (!page.has_more && !page.coverage.unobserved_tail) for (const [source, decoder] of decoderRef.current.entries()) { const result = appendBounded(nextText, source, decoder.decode()); nextText = result.value; clipped = clipped || result.clipped; }
    outputCursorRef.current = page.next_cursor; sourceTextRef.current = nextText; clippedRef.current = clipped; setOutput(page); setOutputCoverage(page.coverage); setSourceText(nextText); setOutputClipped(clipped); setOutputHasMore(page.has_more && page.next_cursor > cursor);
  }, []);
  const fetchOutput = useCallback(async (target: JobTarget, generation: number, reset: boolean): Promise<void> => { const cursor = reset ? 0 : outputCursorRef.current; const page = await client?.jobsOutput({ job_id: target.job_id, job_attempt_id: target.job_attempt_id, cursor, max_bytes: 64 * 1024 }); if (page !== undefined && isCurrent(target, generation)) { if (reset) resetOutput(); appendOutput(page, cursor); } }, [appendOutput, client, isCurrent, resetOutput]);
  const refreshDetail = useCallback(async (target: JobTarget, generation: number, background = false): Promise<void> => {
    if (client === undefined || detailBusyRef.current || !isCurrent(target, generation)) return; detailBusyRef.current = true; setBusy(true);
    try { const nextStatus = await client.jobsStatus({ job_id: target.job_id, job_attempt_id: target.job_attempt_id }); if (!isCurrent(target, generation)) return; setStatus(nextStatus); setDetailError(null); if (!nextStatus.output_unavailable) await fetchOutput(target, generation, false); }
    catch (cause: unknown) {
      if (!isCurrent(target, generation)) return;
      // An archived or deleted job leaves the active jobs home; polling its status would repeat the refusal every 2 s.
      if (typeof cause === 'object' && cause !== null && 'code' in cause && cause.code === 'ERR-JOB-MISSING') { generationRef.current += 1; selectedRef.current = null; setSelected(null); setStatus(null); resetOutput(); setDetailError(null); setNotice('The selected job was archived or deleted.'); return; }
      // A failed background poll keeps the last observed status and output; the bridge already logged the cause.
      if (!background) setDetailError(messageOf(cause));
    } finally { detailBusyRef.current = false; if (mountedRef.current) setBusy(false); }
  }, [client, fetchOutput, isCurrent, resetOutput]);
  const loadOutput = useCallback(async (reset: boolean): Promise<void> => {
    const target = selectedRef.current; const generation = generationRef.current; if (target === null || client === undefined || detailBusyRef.current) return; detailBusyRef.current = true; setBusy(true);
    try { await fetchOutput(target, generation, reset); if (isCurrent(target, generation)) setDetailError(null); } catch (cause: unknown) { if (isCurrent(target, generation)) setDetailError(messageOf(cause)); } finally { detailBusyRef.current = false; if (mountedRef.current) setBusy(false); }
  }, [client, fetchOutput, isCurrent]);
  useEffect(() => { if (selected !== null) void refreshDetail(selected, generationRef.current); }, [refreshDetail, selected]);
  useEffect(() => { if (client === undefined) return undefined; void loadList(pageCursorRef.current, pageHistoryRef.current); return subscribePushedRead(client, 'jobs', async () => { void refreshList(); const target = selectedRef.current; if (target) void refreshDetail(target, generationRef.current, true); }); }, [client, loadList, refreshDetail, refreshList]);

  const cancel = async (): Promise<void> => {
    const currentStatus = status; if (client === undefined || currentStatus === null) return;
    const target = { job_id: currentStatus.job.job_id, job_attempt_id: currentStatus.job.job_attempt_id }; const generation = generationRef.current;
    if (!currentStatus.can_cancel || currentStatus.job.control_revision < 1 || cancelBusyRef.current.has(targetKey(target))) return;
    const key = targetKey(target); const known = cancelIds.current.get(key); const commandId = known?.revision === currentStatus.job.control_revision ? known.commandId : newJobCommandId(); cancelIds.current.set(key, { revision: currentStatus.job.control_revision, commandId }); cancelBusyRef.current.add(key); setPendingCancel(key); setNotice('Cancellation request pending.'); setCancelError(null);
    try { const reply = await client.jobsCancel({ job_id: target.job_id, job_attempt_id: target.job_attempt_id, command_id: commandId, expected_revision: currentStatus.job.control_revision }); if (!isCurrent(target, generation)) return; setNotice(`Cancellation receipt ${String(reply.action.receipt.receipt_id || '')} received.`); setStatus({ ...currentStatus, job: reply.job, actions: [...currentStatus.actions.filter((action) => action.receipt.command_id !== commandId), reply.action], can_cancel: reply.job.state !== 'terminal' && currentStatus.can_cancel }); await refreshList(); await refreshDetail(target, generation); }
    catch (cause: unknown) { if (isCurrent(target, generation)) { setNotice(null); setCancelError(messageOf(cause)); } } finally { cancelBusyRef.current.delete(key); if (mountedRef.current) setPendingCancel((current) => current === key ? null : current); }
  };

  const selectedJob = selected === null ? undefined : jobs.find((job) => targetKey(job) === targetKey(selected)); const shownJob = status?.job || selectedJob; const hostUnavailable = client === undefined || client.hostState() === 'no-host'; const coverage = outputCoverage || status?.output || null; const latestAction = status?.actions?.[status.actions.length - 1]; const pendingCurrent = status !== null && pendingCancel === targetKey(status.job); const canCancel = status?.can_cancel === true && status.job.control_revision >= 1;
  return <div className="jobs" aria-labelledby="jobs-heading"><header className="jobs__header"><div><h1 id="jobs-heading">Command jobs</h1><p>Background command work retained by the host.</p></div><StatusIndicator state={hostUnavailable ? stateFor('unavailable') : !listLoaded ? stateFor('loading') : error ? stateFor('stale') : stateFor('healthy')} /></header>
    {error ? <div className="jobs__notice jobs__notice--error" role="alert">A jobs request failed; showing the last known state. {error}</div> : null}{notice ? <div className="jobs__notice" role="status">{notice}</div> : null}
    {hostUnavailable ? <p className="jobs__empty">The native host is unavailable.</p> : !listLoaded ? <p className="jobs__empty jobs__loading"><StatusIndicator state={stateFor('loading')} />Loading command jobs…</p> : jobs.length === 0 && shownJob === undefined ? <p className="jobs__empty">{error ? 'No last-known jobs are available.' : 'No command jobs observed.'}</p> : <div className="jobs__body">
      <section className="jobs__list" aria-label="Command jobs">
        {jobs.length === 0 ? <p className="jobs__muted">No jobs in this page.</p> : jobs.map((job) => <button type="button" aria-pressed={selected !== null && targetKey(selected) === targetKey(job)} aria-current={selected !== null && targetKey(selected) === targetKey(job) ? 'true' : undefined} className={`jobs__row${selected && targetKey(selected) === targetKey(job) ? ' jobs__row--selected' : ''}`} key={targetKey(job)} onClick={() => selectTarget(job)}><StatusIndicator state={statusState(job)} /><span className="jobs__row-command">{commandLabel(job)}</span><span className="jobs__row-id">{displayId(job.job_id)}</span></button>)}
        <div className="jobs__page-actions">{pageHistory.length ? <button type="button" className="jobs__load-more" disabled={listBusy} onClick={() => { const history = [...pageHistory]; const cursor = history.pop(); void loadList(cursor, history); }}>Previous jobs</button> : null}{nextCursor ? <button type="button" className="jobs__load-more" disabled={listBusy} onClick={() => void loadList(nextCursor, [...pageHistory, pageCursor])}>Next jobs</button> : null}</div>
      </section>
      <section className="jobs__detail" aria-label="Selected command job">
        {shownJob ? <>
          <div className="jobs__detail-heading"><StatusIndicator state={statusState(shownJob)} /><div><h2>{commandLabel(shownJob)}</h2><p>{displayId(shownJob.job_id)} · attempt {displayId(shownJob.job_attempt_id)}</p></div></div>
          <dl className="jobs__facts jobs__facts--essential"><div><dt>State</dt><dd>{shownJob.state}</dd></div><div><dt>Revision</dt><dd>{shownJob.control_revision}</dd></div><div><dt>Outcome</dt><dd>{shownJob.outcome || 'not observed'}</dd></div><div><dt>Reason</dt><dd title={shownJob.reason_code || undefined}>{shownJob.reason_code ? reasonText(shownJob.reason_code) : 'not observed'}</dd></div>{status?.owner_observation ? <div><dt>Owner hold</dt><dd>{textValue(status.owner_observation.state)}: {textValue(status.owner_observation.reason)}</dd></div> : null}{status?.waiter ? <div><dt>Conversation turn</dt><dd title={status.waiter.fence_reason || undefined}>{waiterText(status.waiter)}</dd></div> : null}{status?.result_delivery ? <div><dt>Result delivery</dt><dd title={status.result_delivery.reason_code || undefined}>{deliveryText(status.result_delivery)}</dd></div> : null}</dl>
          {latestAction ? <p className="jobs__action-state" role="status">{actionHeading(latestAction)}: {actionMessage(latestAction)}</p> : null}
          {canCancel ? <button type="button" className="jobs__cancel" disabled={pendingCurrent} onClick={() => void cancel()}>{pendingCurrent ? 'Requesting cancellation…' : 'Cancel command'}</button> : null}
          <JobGoalTag client={client} jobId={shownJob.job_id} running={shownJob.state !== 'terminal'} />
          <JobsOutput page={output} coverage={coverage} sourceText={sourceText} clipped={outputClipped} busy={busy} canQuery={status !== null && !status.output_unavailable} hasMore={outputHasMore} onMore={() => void loadOutput(false)} onReload={() => void loadOutput(true)} />
          <details className="jobs__execution"><summary>Execution and provenance</summary><dl className="jobs__facts"><div><dt>Arguments</dt><dd>{shownJob.command?.args?.length ? shownJob.command.args.join(' ') : 'not observed'}</dd></div><div><dt>Requested runtime</dt><dd>{textValue(shownJob.command?.runtime)}</dd></div><div><dt>Resolved runtime</dt><dd>{textValue(shownJob.command?.resolved_runtime)}</dd></div><div><dt>Requested workdir</dt><dd>{textValue(shownJob.command?.workdir)}</dd></div><div><dt>Resolved workdir</dt><dd>{textValue(shownJob.command?.resolved_workdir)}</dd></div><div><dt>Producer principal</dt><dd>{producerValue(shownJob, 'principal_id')}</dd></div><div><dt>Producer host</dt><dd>{producerValue(shownJob, 'host_id')}</dd></div><div><dt>Conversation</dt><dd>{producerValue(shownJob, 'conversation_id')}</dd></div><div><dt>Operation</dt><dd>{producerValue(shownJob, 'operation_id')}</dd></div></dl></details>
        </> : <p className="jobs__muted">Select a command job to inspect its status.</p>}
      </section>
    </div>}
  </div>;
}

export function JobsPanel({ client }: JobsPanelProps): ReactElement { return useJobsPanel(client); }

export default JobsPanel;
