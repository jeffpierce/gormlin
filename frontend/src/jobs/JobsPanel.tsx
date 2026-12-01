import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import { newJobCommandId } from '../bridge/jobsClient';
import type { JobOutputCoverage, JobOutputPage, JobRecord, JobStatus, JobTarget } from '../bridge/generated/jobs.gen';
import { JobGoalTag } from './JobGoalTag';
import { JobActionHistory } from './JobActionHistory';
import { JobOutputCoverageReasons } from './JobOutputCoverageReasons';
import { JobResourceResolution } from './JobResourceResolution';
import { JobsListRow } from './JobsListRow';
import { HeldJobResults } from './HeldJobResults';
import { actionHeading, actionMessage } from './jobActionText';
import { deliveryText, waiterText } from './jobForegroundText';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { reasonText } from '../control-plane/reasonText';
import { beginObservation, createLatestWorkQueue, currentObservation, emptyObservation, failedObservation, observationMessage, observationTime, type LatestWorkQueue, type ObservationStatus, type ObservationState, unavailableObservation } from './jobsObservation';
import { jobsListReadFailed, observeJobsDetail, startJobsListRequest, useJobsListPaint, useJobsPanelOpen, type ListReceipt } from './jobsListTiming';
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
function producerValue(job: JobRecord, name: keyof JobRecord['producer']): string { return textValue(job.producer?.[name]); }

type ListRead = { readonly cursor: string | undefined; readonly history: readonly (string | undefined)[]; readonly identity: string; readonly revision: number };
type OutputRead = 'next' | 'reload';
type DetailRead = { readonly target: JobTarget; readonly generation: number; readonly status: boolean; readonly outputs: readonly OutputRead[]; readonly statusRevision: number; readonly listReceipt?: ListReceipt };

function mergeDetailReads(pending: DetailRead, incoming: DetailRead): DetailRead {
  if (targetKey(pending.target) !== targetKey(incoming.target) || pending.generation !== incoming.generation) return incoming;
  const outputs = [...pending.outputs, ...incoming.outputs].filter((mode, index, all) => index === 0 || mode !== all[index - 1]);
  return { ...incoming, status: pending.status || incoming.status, outputs,
    statusRevision: incoming.status ? incoming.statusRevision : pending.statusRevision,
    listReceipt: incoming.status ? incoming.listReceipt : pending.listReceipt };
}

function observationIndicator(state: ObservationState): PresentationState {
  return state === 'current' ? stateFor('healthy') : stateFor(state);
}

function JobsOutput({ page, coverage, sourceText, clipped, busy, canQuery, hasMore, observation, onMore, onReload }: { page: JobOutputPage | null; coverage: JobOutputCoverage | null; sourceText: SourceText; clipped: boolean; busy: boolean; canQuery: boolean; hasMore: boolean; observation: ObservationStatus; onMore: () => void; onReload: () => void }): ReactElement {
  const sources = Object.entries(sourceText);
  const emptyMessage = page === null ? 'No output page has been observed yet.' : 'No displayable output was returned in the observed page.';
  return <section className="jobs__output" aria-labelledby="jobs-output-heading" aria-busy={busy || undefined}><div className="jobs__section-heading" id="jobs-output-heading">Output</div>
    <div className={`jobs__observation jobs__observation--${observation.state}`} role="status" aria-live="polite"><StatusIndicator state={observationIndicator(observation.state)} /><span>{observationMessage(observation, 'retained output')}</span></div>
    {sources.length === 0 ? <p className="jobs__muted">{emptyMessage}</p> : sources.map(([source, text]) => <div className="jobs__output-source" key={source}><h3>{source}</h3><pre className="jobs__output-text" aria-label={`${source} command output`}>{text}</pre></div>)}
    {clipped ? <p className="jobs__tail" role="status">Rendered output is clipped to a bounded recent view.</p> : null}
    {(page?.redacted_bytes ?? 0) > 0 ? <p className="jobs__tail" role="status">Masked {page?.redacted_bytes} credential-shaped output bytes in the current page. Byte offsets are unchanged.</p> : null}
    {page?.redaction_context_incomplete ? <p className="jobs__tail" role="status">Redaction context is incomplete: output has gaps or an open/unknown tail. Not all credentials can be recognized.</p> : null}
    {coverage ? <dl className="jobs__coverage"><div><dt>Retained</dt><dd>{coverage.retained_bytes} bytes</dd></div><div><dt>Dropped</dt><dd>{coverage.dropped_bytes} bytes</dd></div><div><dt>Drain</dt><dd>{coverage.drain_complete ? 'complete' : 'incomplete'}</dd></div><div><dt>Tail</dt><dd>{coverage.unobserved_tail ? 'incomplete' : 'observed'}</dd></div></dl> : null}
    <JobOutputCoverageReasons reasons={coverage?.loss_reasons ?? []} />{coverage?.unobserved_tail ? <p className="jobs__tail" role="status">Output has an incomplete tail.</p> : null}
    <div className="jobs__output-actions"><button type="button" className="jobs__load-more" disabled={!canQuery} onClick={onReload}>Reload output view</button>{hasMore ? <button type="button" className="jobs__load-more" disabled={!canQuery} onClick={onMore}>Load more output</button> : null}</div>
    {page === null ? null : <span className="jobs__sr-only">Output cursor {page.next_cursor}.</span>}
  </section>;
}

export interface JobsPanelProps { readonly client: HostClient | undefined; }

/** The command reader and its exact action state are owned by the shell, so the
 * Admin-only view can unmount while another stage is open without dropping a
 * selected attempt, output cursor, pending cancellation, or retained receipt. */
export function useJobsPanel(client: HostClient | undefined, visible = true): ReactElement {
  const open = useJobsPanelOpen('command_jobs', visible);
  const [listReceipt, setListReceipt] = useState<ListReceipt | null>(null);
  const painted = useJobsListPaint(open, listReceipt);
  const [jobs, setJobs] = useState<readonly JobRecord[]>([]); const [selected, setSelected] = useState<JobTarget | null>(null); const [status, setStatus] = useState<JobStatus | null>(null); const [output, setOutput] = useState<JobOutputPage | null>(null);
  const [sourceText, setSourceText] = useState<SourceText>({}); const [outputCoverage, setOutputCoverage] = useState<JobOutputCoverage | null>(null); const [outputHasMore, setOutputHasMore] = useState(false); const [outputClipped, setOutputClipped] = useState(false);
  const [nextCursor, setNextCursor] = useState<string | undefined>(); const [pageCursor, setPageCursor] = useState<string | undefined>(); const [pageHistory, setPageHistory] = useState<readonly (string | undefined)[]>([]);
  const [listObservation, setListObservation] = useState<ObservationStatus>(() => emptyObservation()); const [detailObservation, setDetailObservation] = useState<ObservationStatus>(() => emptyObservation()); const [outputObservation, setOutputObservation] = useState<ObservationStatus>(() => emptyObservation());
  const [cancelError, setCancelError] = useState<string | null>(null); const [notice, setNotice] = useState<string | null>(null); const [busy, setBusy] = useState(false); const [listBusy, setListBusy] = useState(false); const [pendingCancel, setPendingCancel] = useState<string | null>(null);
  const mountedRef = useRef(false); const clientRef = useRef(client); clientRef.current = client; const selectedRef = useRef<JobTarget | null>(null); const generationRef = useRef(0);
  const listRevisionRef = useRef(0); const statusRevisionRef = useRef(0); const requestedListRef = useRef<{ cursor: string | undefined; history: readonly (string | undefined)[] }>({ cursor: undefined, history: [] });
  const pageCursorRef = useRef<string | undefined>(); const pageHistoryRef = useRef<readonly (string | undefined)[]>([]); const statusRef = useRef<JobStatus | null>(null); const statusTargetRef = useRef<string | null>(null);
  const listClientRef = useRef<HostClient | undefined>(undefined); const statusClientRef = useRef<HostClient | undefined>(undefined); const outputClientRef = useRef<HostClient | undefined>(undefined);
  const outputCursorRef = useRef(0); const decoderRef = useRef(new Map<string, TextDecoder>()); const sourceTextRef = useRef<SourceText>({}); const clippedRef = useRef(false);
  const listRunnerRef = useRef<(read: ListRead) => Promise<void>>(async () => undefined); const detailRunnerRef = useRef<(read: DetailRead) => Promise<void>>(async () => undefined);
  const listQueueRef = useRef<LatestWorkQueue<ListRead> | null>(null); const detailQueueRef = useRef<LatestWorkQueue<DetailRead> | null>(null);
  const isCurrent = useCallback((target: JobTarget, generation: number): boolean => mountedRef.current && generationRef.current === generation && selectedRef.current !== null && targetKey(selectedRef.current) === targetKey(target), []);
  const resetOutput = useCallback(() => { outputCursorRef.current = 0; decoderRef.current = new Map(); sourceTextRef.current = {}; clippedRef.current = false; setOutput(null); setSourceText({}); setOutputCoverage(null); setOutputHasMore(false); setOutputClipped(false); }, []);
  const selectTarget = useCallback((job: JobRecord): void => {
    const target = { job_id: job.job_id, job_attempt_id: job.job_attempt_id }; const identity = targetKey(target); generationRef.current += 1; selectedRef.current = target; statusRef.current = null; statusTargetRef.current = null; statusClientRef.current = undefined; outputClientRef.current = undefined;
    setSelected(target); setStatus(null); setDetailObservation(emptyObservation(identity)); setOutputObservation(emptyObservation(identity)); setNotice(null); setCancelError(null); resetOutput();
  }, [resetOutput]);

  const listOpenRef = useRef(open); listOpenRef.current = open;
  const performList = useCallback(async (read: ListRead): Promise<void> => {
    const request = open && startJobsListRequest(open, read.cursor);
    const current = () => mountedRef.current && clientRef.current === client &&
      listOpenRef.current === open && read.revision === listRevisionRef.current;
    try {
      if (client === undefined) throw new Error('The native host client is unavailable.');
      const page = await client.jobsList({ limit: 50, ...(read.cursor === undefined ? {} : { cursor: read.cursor }) }, request?.observeCorrelation);
      if (!current()) return;
      if (request) setListReceipt({ request, receivedAt: performance.now(), rows: page.jobs.length });
      pageCursorRef.current = read.cursor; pageHistoryRef.current = read.history; listClientRef.current = client; setPageCursor(read.cursor); setPageHistory(read.history); setJobs(page.jobs); setNextCursor(page.next_cursor || undefined); setListObservation(currentObservation(read.identity));
      if (selectedRef.current === null && page.jobs[0]) selectTarget(page.jobs[0]);
    } catch (cause: unknown) {
      if (current()) {
        if (request) jobsListReadFailed(request, cause, listClientRef.current !== undefined);
        setListObservation((previous) => failedObservation(previous, read.identity, messageOf(cause)));
      }
    }
  }, [client, open, selectTarget]);
  listRunnerRef.current = performList;
  const requestList = useCallback((cursor: string | undefined, history: readonly (string | undefined)[]): Promise<void> => {
    const identity = cursor === undefined ? 'first jobs page' : `jobs page after cursor ${cursor}`; requestedListRef.current = { cursor, history };
    const read = { cursor, history, identity, revision: ++listRevisionRef.current }; setListObservation((previous) => beginObservation(previous, identity));
    return listQueueRef.current?.request(read) ?? Promise.resolve();
  }, []);
  const refreshList = useCallback(() => requestList(requestedListRef.current.cursor, requestedListRef.current.history), [requestList]);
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
  const fetchOutput = useCallback(async (target: JobTarget, generation: number, mode: OutputRead): Promise<void> => {
    if (client === undefined) throw new Error('The native host client is unavailable.');
    const cursor = mode === 'reload' ? 0 : outputCursorRef.current; const page = await client.jobsOutput({ job_id: target.job_id, job_attempt_id: target.job_attempt_id, cursor, max_bytes: 64 * 1024 });
    if (!isCurrent(target, generation) || clientRef.current !== client) return;
    if (mode === 'reload') resetOutput(); appendOutput(page, cursor);
  }, [appendOutput, client, isCurrent, resetOutput]);
  const performDetail = useCallback(async (read: DetailRead): Promise<void> => {
    const identity = targetKey(read.target);
    if (!isCurrent(read.target, read.generation) || client === undefined || clientRef.current !== client) return;
    if (read.status) {
      try {
        const nextStatus = await client.jobsStatus(read.target, read.listReceipt && observeJobsDetail(read.listReceipt, identity));
        if (!isCurrent(read.target, read.generation) || clientRef.current !== client || read.statusRevision !== statusRevisionRef.current) return;
        statusRef.current = nextStatus; statusTargetRef.current = identity; statusClientRef.current = client; setStatus(nextStatus); setDetailObservation(currentObservation(identity));
        if (nextStatus.output_unavailable) setOutputObservation((previous) => unavailableObservation(previous, identity, nextStatus.output_error || 'The host reports retained output as unavailable.'));
      } catch (cause: unknown) {
        if (!isCurrent(read.target, read.generation) || clientRef.current !== client || read.statusRevision !== statusRevisionRef.current) return;
        const causeText = messageOf(cause);
        if (typeof cause === 'object' && cause !== null && 'code' in cause && cause.code === 'ERR-JOB-MISSING') {
          generationRef.current += 1; selectedRef.current = null; statusRef.current = null; statusTargetRef.current = null; statusClientRef.current = undefined; outputClientRef.current = undefined; setSelected(null); setStatus(null); resetOutput();
          setDetailObservation(failedObservation(emptyObservation(identity), identity, causeText)); setOutputObservation(failedObservation(emptyObservation(identity), identity, causeText)); setNotice('The selected job was archived or deleted.'); return;
        }
        setDetailObservation((previous) => failedObservation(previous, identity, causeText));
        if (read.outputs.length) setOutputObservation((previous) => failedObservation(previous, identity, `Output was not refreshed because job status could not be read: ${causeText}`));
        return;
      }
    }
    if (read.outputs.length === 0 || !isCurrent(read.target, read.generation) || clientRef.current !== client) return;
    const observedStatus = statusRef.current;
    if (statusTargetRef.current !== identity || observedStatus === null) return;
    if (observedStatus.output_unavailable) { setOutputObservation((previous) => unavailableObservation(previous, identity, observedStatus.output_error || 'The host reports retained output as unavailable.')); return; }
    for (const mode of read.outputs) {
      if (!isCurrent(read.target, read.generation) || clientRef.current !== client) return;
      try {
        await fetchOutput(read.target, read.generation, mode);
        if (isCurrent(read.target, read.generation) && clientRef.current === client) { outputClientRef.current = client; setOutputObservation(currentObservation(identity)); }
      } catch (cause: unknown) {
        if (isCurrent(read.target, read.generation) && clientRef.current === client) setOutputObservation((previous) => failedObservation(previous, identity, messageOf(cause)));
        return;
      }
    }
  }, [client, fetchOutput, isCurrent, resetOutput]);
  detailRunnerRef.current = performDetail;
  const requestDetail = useCallback((target: JobTarget, generation: number, readStatus: boolean, outputs: readonly OutputRead[] = ['next'], receipt?: ListReceipt): Promise<void> => {
    if (!isCurrent(target, generation)) return Promise.resolve();
    const identity = targetKey(target); const statusRevision = readStatus ? ++statusRevisionRef.current : statusRevisionRef.current;
    const scheduledOutputs: readonly OutputRead[] = outputs.length > 0 && client !== undefined && outputClientRef.current !== client ? ['reload'] : outputs;
    if (readStatus) setDetailObservation((previous) => beginObservation(previous, identity));
    if (scheduledOutputs.length) setOutputObservation((previous) => beginObservation(previous, identity));
    if (client === undefined) {
      if (readStatus) setDetailObservation((previous) => failedObservation(previous, identity, 'The native host client is unavailable.'));
      if (scheduledOutputs.length) setOutputObservation((previous) => failedObservation(previous, identity, 'The native host client is unavailable.'));
      return Promise.resolve();
    }
    return detailQueueRef.current?.request({ target, generation, status: readStatus, outputs: scheduledOutputs, statusRevision, listReceipt: receipt }) ?? Promise.resolve();
  }, [client, isCurrent]);
  const loadOutput = useCallback((mode: OutputRead): Promise<void> => {
    const target = selectedRef.current; return target === null ? Promise.resolve() : requestDetail(target, generationRef.current, false, [mode]);
  }, [requestDetail]);
  useEffect(() => {
    mountedRef.current = true;
    if (client !== undefined && listClientRef.current !== client) {
      requestedListRef.current = { cursor: undefined, history: [] }; pageCursorRef.current = undefined; pageHistoryRef.current = [];
      setPageCursor(undefined); setPageHistory([]); setNextCursor(undefined);
    }
    const listQueue = createLatestWorkQueue<ListRead>((read) => listRunnerRef.current(read), (_pending, incoming) => incoming, setListBusy);
    const detailQueue = createLatestWorkQueue((read) => detailRunnerRef.current(read), mergeDetailReads, setBusy);
    listQueueRef.current = listQueue; detailQueueRef.current = detailQueue;
    if (client === undefined) setBusy(false);
    return () => {
      mountedRef.current = false; generationRef.current += 1; listRevisionRef.current += 1; listQueue.stop(); detailQueue.stop();
      if (listQueueRef.current === listQueue) listQueueRef.current = null;
      if (detailQueueRef.current === detailQueue) detailQueueRef.current = null;
    };
  }, [client]);
  useEffect(() => {
    if (!open) return;
    if (client === undefined) { void refreshList(); return; }
    return subscribePushedRead(client, 'jobs', refreshList, { minGapMs: 500 });
  }, [client, open, refreshList]);
  useEffect(() => {
    if (painted && selected !== null) void requestDetail(selected, generationRef.current, true, ['next'], painted);
  }, [client, painted, requestDetail, selected]);

  // A stop is never gated on a fresh status read, a revision or an earlier stop: it names the job and the host acts at once.
  // Pressing it again is safe (the host answers already-stopping or already-ended).
  const cancel = async (given?: JobRecord): Promise<void> => {
    const selectedNow = selectedRef.current; const job = given ?? (status !== null && selectedNow !== null && targetKey(status.job) === targetKey(selectedNow) ? status.job : jobs.find((candidate) => selectedNow !== null && targetKey(candidate) === targetKey(selectedNow)));
    if (client === undefined || client.hostState() === 'no-host' || job === undefined || job.state === 'terminal') return;
    const target = { job_id: job.job_id, job_attempt_id: job.job_attempt_id }; const generation = generationRef.current; const key = targetKey(target); const commandId = newJobCommandId();
    setPendingCancel(key); setNotice('Stopping the command.'); setCancelError(null);
    try {
      const reply = await client.jobsCancel({ job_id: target.job_id, job_attempt_id: target.job_attempt_id, command_id: commandId });
      void client.uiEvent({ level: 'info', event: 'jobs.cancel_receipt', surface: 'jobs', fields: { job_id: target.job_id, command_id: commandId, receipt_id: reply.action.receipt.receipt_id || '', disposition: reply.disposition ?? '', action_state: reply.action.state } }).catch(() => undefined);
      if (!mountedRef.current) return;
      setNotice(reply.disposition === 'already_ended' ? 'The command had already finished.' : reply.disposition === 'already_stopping' ? 'The command was already being stopped.' : 'Stop sent.');
      await Promise.all([refreshList(), isCurrent(target, generation) ? requestDetail(target, generation, true) : Promise.resolve()]);
    } catch (cause: unknown) { if (mountedRef.current) { setNotice(null); setCancelError(messageOf(cause)); } }
    finally { if (mountedRef.current) setPendingCancel((current) => current === key ? null : current); }
  };

  const selectedJob = selected === null ? undefined : jobs.find((job) => targetKey(job) === targetKey(selected)); const statusMatches = status !== null && selected !== null && targetKey(status.job) === targetKey(selected); const selectedStatus = statusMatches ? status : null; const shownJob = selectedStatus?.job || selectedJob;
  const hostUnavailable = client === undefined || client.hostState() === 'no-host'; const listState: ObservationState = hostUnavailable ? 'unavailable' : listObservation.observedAt !== null && listClientRef.current !== client ? 'stale' : listObservation.state;
  const detailIdentity = selected === null ? null : targetKey(selected); const detailState: ObservationState = detailIdentity !== null && detailObservation.requestedIdentity === detailIdentity ? detailObservation.state : 'loading';
  const outputState = detailIdentity !== null && outputObservation.requestedIdentity === detailIdentity ? outputObservation : emptyObservation(detailIdentity);
  const detailDisplayState: ObservationState = hostUnavailable && detailIdentity !== null ? 'unavailable' : detailObservation.observedAt !== null && statusClientRef.current !== client ? 'stale' : detailState;
  const outputDisplayState: ObservationStatus = hostUnavailable ? { ...outputState, state: 'unavailable', cause: 'The native host is unavailable.' } : outputState.observedAt !== null && outputClientRef.current !== client ? { ...outputState, state: 'stale', cause: `The host connection changed since this output was read.${outputState.cause ? ` Latest read cause: ${outputState.cause}` : ''}` } : outputState;
  const detailMessage = hostUnavailable && detailIdentity !== null
    ? detailObservation.observedAt !== null ? `The native host is unavailable. Job status for ${detailObservation.identity} was last observed ${observationTime(detailObservation.observedAt)}.${detailObservation.cause ? ` The latest read failed: ${detailObservation.cause}` : ''}` : `The native host is unavailable. Job status for ${detailIdentity} has not been observed.${detailObservation.cause ? ` ${detailObservation.cause}` : ''}`
    : detailObservation.observedAt !== null && statusClientRef.current !== client ? `The host connection changed. Job status for ${detailObservation.identity} was last observed ${observationTime(detailObservation.observedAt)}; refresh it to confirm the current host.${detailObservation.cause ? ` Latest read cause: ${detailObservation.cause}` : ''}`
    : observationMessage(detailObservation, 'job status');
  const detailCurrent = !hostUnavailable && statusClientRef.current === client && detailState === 'current' && selectedStatus !== null && detailObservation.identity === detailIdentity;
  const outputCanQuery = detailCurrent && selectedStatus !== null && !selectedStatus.output_unavailable;
  const coverage = outputCoverage || selectedStatus?.output || null; const latestAction = selectedStatus?.actions?.[0];
  const pendingCurrent = selectedStatus !== null && pendingCancel === targetKey(selectedStatus.job);
  const canCancel = !hostUnavailable && shownJob !== undefined && shownJob.state !== 'terminal';
  const canResolveFromLastStatus = !detailCurrent && !hostUnavailable && statusClientRef.current === client && selectedStatus?.can_resolve_retaining_resources === true;
  const listMessage = hostUnavailable
    ? listObservation.observedAt !== null ? `The native host is unavailable. Showing ${listObservation.identity} last observed ${observationTime(listObservation.observedAt)}.${listObservation.cause ? ` The latest read failed: ${listObservation.cause}` : ''}` : `The native host is unavailable. ${listObservation.cause ?? 'No jobs list has been successfully observed.'}`
    : listObservation.observedAt !== null && listClientRef.current !== client ? `The host connection changed. Showing ${listObservation.identity} last observed ${observationTime(listObservation.observedAt)}; refresh the list to confirm this host.${listObservation.cause ? ` Latest read cause: ${listObservation.cause}` : ''}`
    : observationMessage(listObservation, 'command jobs');
  const listObserved = listObservation.identity !== null; const emptyList = listObserved && jobs.length === 0 && shownJob === undefined;
  return <div className="jobs" aria-labelledby="jobs-heading"><header className="jobs__header"><div><h1 id="jobs-heading">Command jobs</h1></div></header>
    {notice ? <div className="jobs__notice" role="status">{notice}</div> : null}{cancelError ? <div className="jobs__notice jobs__notice--error" role="alert">Cancellation was not confirmed: {cancelError}</div> : null}
    <div className={`jobs__observation jobs__observation--${listState}`} role="status" aria-live="polite"><StatusIndicator state={observationIndicator(listState)} /><span>{listMessage}</span><button type="button" className="jobs__load-more" disabled={client === undefined} onClick={() => void refreshList()}>Refresh jobs</button>{requestedListRef.current.cursor !== undefined && (listState === 'stale' || listState === 'unavailable') && <button type="button" className="jobs__load-more" disabled={client === undefined} onClick={() => void requestList(undefined, [])}>Newest jobs</button>}</div>
    {emptyList ? <p className="jobs__empty">{listState === 'current' ? 'No command jobs were observed on this page.' : 'The last successful jobs page was empty.'}</p> : null}
    {!listObserved && listObservation.state === 'unavailable' ? <p className="jobs__empty">No command jobs could be read yet.</p> : null}
    {listObserved && !emptyList ? <div className="jobs__body">
      <section className="jobs__list" aria-label="Command jobs" aria-busy={listBusy || undefined}>
        {jobs.length === 0 ? <p className="jobs__muted">No jobs in this observed page.</p> : jobs.map((job) => <JobsListRow key={targetKey(job)} job={job} state={statusState(job)} label={commandLabel(job)} shortId={displayId(job.job_id)}
          selected={selected !== null && targetKey(selected) === targetKey(job)} onSelect={selectTarget} canCancel={!hostUnavailable && job.state !== 'terminal'} onCancel={() => void cancel(job)} />)}
        <div className="jobs__page-actions">{pageHistory.length ? <button type="button" className="jobs__load-more" onClick={() => { const history = [...pageHistory]; const cursor = history.pop(); void requestList(cursor, history); }}>Previous jobs</button> : null}{nextCursor ? <button type="button" className="jobs__load-more" onClick={() => void requestList(nextCursor, [...pageHistory, pageCursor])}>Next jobs</button> : null}</div>
      </section>
      <section className="jobs__detail" aria-label="Selected command job" aria-busy={busy || undefined}>
        {shownJob ? <>
          <div className={`jobs__observation jobs__observation--${detailDisplayState}`} role="status" aria-live="polite"><StatusIndicator state={observationIndicator(detailDisplayState)} /><span>{detailMessage}</span><button type="button" className="jobs__load-more" disabled={client === undefined} onClick={() => { const target = selectedRef.current; if (target) void requestDetail(target, generationRef.current, true); }}>Refresh selected job</button></div>
          <div className="jobs__detail-heading"><StatusIndicator state={detailCurrent ? statusState(shownJob) : observationIndicator(detailDisplayState)} /><div><h2>{commandLabel(shownJob)}</h2><p>{displayId(shownJob.job_id)} · attempt {displayId(shownJob.job_attempt_id)}</p></div></div>
          <dl className="jobs__facts jobs__facts--essential"><div><dt>{detailCurrent ? 'State' : selectedStatus ? 'Last observed state' : 'State from last jobs page'}</dt><dd>{shownJob.state}</dd></div><div><dt>Revision</dt><dd>{shownJob.control_revision}</dd></div><div><dt>Outcome</dt><dd>{shownJob.outcome || 'not observed'}</dd></div><div><dt>Reason</dt><dd title={shownJob.reason_code || undefined}>{shownJob.reason_code ? reasonText(shownJob.reason_code) : 'not observed'}</dd></div>{selectedStatus?.owner_observation ? <div><dt>Owner hold</dt><dd>{textValue(selectedStatus.owner_observation.state)}: {textValue(selectedStatus.owner_observation.reason)}</dd></div> : null}{selectedStatus?.waiter ? <div><dt>Conversation turn</dt><dd title={selectedStatus.waiter.fence_reason || undefined}>{waiterText(selectedStatus.waiter)}</dd></div> : null}{selectedStatus?.result_delivery ? <div><dt>Result delivery</dt><dd title={selectedStatus.result_delivery.reason_code || undefined}>{deliveryText(selectedStatus.result_delivery)}</dd></div> : null}</dl>
          <HeldJobResults client={client} jobId={shownJob.job_id} enabled={visible && detailCurrent} />
          {latestAction ? <p className="jobs__action-state" role="status">{actionHeading(latestAction)}: {actionMessage(latestAction)}</p> : null}
          <JobActionHistory key={targetKey(shownJob)} client={client} target={{ job_id: shownJob.job_id, job_attempt_id: shownJob.job_attempt_id }} status={selectedStatus} current={detailCurrent} refresh={() => { const target = selectedRef.current; if (target) void requestDetail(target, generationRef.current, true, []); }} />
          {canCancel ? <button type="button" className="jobs__cancel" onClick={() => void cancel()}>{pendingCurrent ? 'Requesting cancellation.' : 'Cancel command'}</button> : null}
          {canResolveFromLastStatus ? <p className="jobs__action-state" role="status">Resource recovery uses the last observed revision. The host rechecks owner death, process state and output, and refuses a changed revision.</p> : null}
          <JobResourceResolution key={targetKey(shownJob)} client={client} job={shownJob} status={statusClientRef.current === client && !hostUnavailable ? selectedStatus : null} refresh={async () => { await Promise.all([refreshList(), selectedRef.current ? requestDetail(selectedRef.current, generationRef.current, true) : Promise.resolve()]); }} />
          {selectedStatus?.output_error ? <p className="jobs__notice jobs__notice--error" role="status">Retained output could not be inspected ({selectedStatus.output_error}). It is not known to be empty or complete.</p> : null}
          {detailCurrent ? <JobGoalTag client={client} jobId={shownJob.job_id} running={shownJob.state !== 'terminal'} /> : <p className="jobs__muted">Goal actions wait for a current job-status observation.</p>}
          <JobsOutput page={output} coverage={coverage} sourceText={sourceText} clipped={outputClipped} busy={busy} canQuery={outputCanQuery} hasMore={outputHasMore} observation={outputDisplayState} onMore={() => void loadOutput('next')} onReload={() => void loadOutput('reload')} />
          <details className="jobs__execution"><summary>Execution and provenance</summary><dl className="jobs__facts"><div><dt>Arguments</dt><dd>{shownJob.command?.args?.length ? shownJob.command.args.join(' ') : 'not observed'}</dd></div><div><dt>Requested runtime</dt><dd>{textValue(shownJob.command?.runtime)}</dd></div><div><dt>Resolved runtime</dt><dd>{textValue(shownJob.command?.resolved_runtime)}</dd></div><div><dt>Requested workdir</dt><dd>{textValue(shownJob.command?.workdir)}</dd></div><div><dt>Resolved workdir</dt><dd>{textValue(shownJob.command?.resolved_workdir)}</dd></div><div><dt>Producer principal</dt><dd>{producerValue(shownJob, 'principal_id')}</dd></div><div><dt>Producer host</dt><dd>{producerValue(shownJob, 'host_id')}</dd></div><div><dt>Conversation</dt><dd>{producerValue(shownJob, 'conversation_id')}</dd></div><div><dt>Operation</dt><dd>{producerValue(shownJob, 'operation_id')}</dd></div></dl></details>
        </> : <p className="jobs__muted">Select a command job to inspect its status.</p>}
      </section>
    </div> : null}
  </div>;
}
export function JobsPanel({ client }: JobsPanelProps): ReactElement { return useJobsPanel(client); }

export default JobsPanel;
