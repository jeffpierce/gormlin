import { useLayoutEffect, useRef, useState } from 'react';
import type { PalaceIndexClient } from '../bridge/palaceIndexClient';
import type { PalaceIndexRecoveryClient } from '../bridge/palaceIndexRecoveryClient';
import type { PalaceIndexRecordedCommand, PalaceIndexRecoveryPage, PalaceIndexRun } from '../bridge/generated/palace.gen';
import './memoryIndexRecovery.css';

type Client = PalaceIndexRecoveryClient & Pick<PalaceIndexClient, 'palaceIndexStatus'>;
type Props = { readonly client: Client | null; readonly database: string; readonly blocked: boolean; readonly onReplayed: () => void };
const clientKeys = new WeakMap<Client, number>(); let nextClientKey = 0;
function clientKey(client: Client | null): number { if (!client) return 0; let key = clientKeys.get(client); if (key === undefined) { key = ++nextClientKey; clientKeys.set(client, key); } return key; }
const errorMessage = (error: unknown): string => error instanceof Error ? error.message :
  typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : 'The request could not be completed.';

// Require explicit target and complete recorded payloads. A malformed response
// is not evidence that a command was absent or that nothing happened.
function validRecord(record: PalaceIndexRecordedCommand, database: string, runID: string): boolean {
  if (!record || record.run_id !== runID || (!!record.start === !!record.control)) return false;
  if (record.start) return (record.applied_attempt === undefined || record.applied_attempt === 0) && record.start.database === database && typeof record.start.command_id === 'string' && record.start.command_id.length > 0 &&
    typeof record.start.archive === 'string' && typeof record.start.mode === 'string';
  const command = record.control;
  return !!command && command.database === database && command.run_id === runID && typeof command.command_id === 'string' &&
    command.command_id.length > 0 && (command.action === 'stop' || command.action === 'resume') &&
    Number.isSafeInteger(command.expected_attempt) && command.expected_attempt > 0 &&
    Number.isSafeInteger(record.applied_attempt) && (record.applied_attempt ?? 0) > 0;
}

function validPage(page: PalaceIndexRecoveryPage, database: string, runID: string, token?: string): boolean {
  return !!page && page.database === database && page.run_id === runID && typeof page.snapshot_token === 'string' &&
    page.snapshot_token.length > 0 && (!token || token === page.snapshot_token) && Array.isArray(page.records) &&
    page.records.every((record) => validRecord(record, database, runID)) && typeof page.legacy_records_present === 'boolean' &&
    (page.next_cursor === undefined || typeof page.next_cursor === 'string');
}

export function MemoryIndexRecovery(props: Props) {
  return <MemoryIndexRecoverySession key={JSON.stringify([clientKey(props.client), props.database])} {...props} />;
}

function MemoryIndexRecoverySession({ client, database, blocked, onReplayed }: Props) {
  const [input, setInput] = useState('');
  const [runID, setRunID] = useState('');
  const [page, setPage] = useState<PalaceIndexRecoveryPage | null>(null);
  const [cursor, setCursor] = useState('');
  const [history, setHistory] = useState<readonly string[]>([]);
  const [selected, setSelected] = useState<number | null>(null);
  const [current, setCurrent] = useState<PalaceIndexRun | null>(null);
  const [currentStale, setCurrentStale] = useState(false);
  const [observing, setObserving] = useState(false);
  const [statusError, setStatusError] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const sequence = useRef(0);
  const mounted = useRef(true);
  const working = useRef(false);
  useLayoutEffect(() => { mounted.current = true; return () => { mounted.current = false; sequence.current++; }; }, []);

  const observe = async (target: string, epoch: number) => {
    if (!client) return;
    try {
      const status = await client.palaceIndexStatus({ database, run_id: target });
      if (!mounted.current || sequence.current !== epoch) return;
      if (status.database !== database || !status.run || status.run.database !== database || status.run.run_id !== target) {
        throw new Error('The host returned an unqualified run observation.');
      }
      setCurrent(status.run); setCurrentStale(false); setStatusError('');
    } catch (cause) {
      if (mounted.current && sequence.current === epoch) { setCurrentStale(true); setStatusError(errorMessage(cause)); }
    } finally {
      if (mounted.current && sequence.current === epoch) setObserving(false);
    }
  };

  const list = async (target: string, nextCursor: string, token: string | undefined, nextHistory: readonly string[]) => {
    if (!client || working.current || blocked) return;
    working.current = true; setBusy(true); setError(''); setNotice(''); setSelected(null);
    const epoch = ++sequence.current;
    setObserving(!nextCursor);
    if (!nextCursor) { setCurrent((prior) => prior?.database === database && prior.run_id === target ? prior : null); setCurrentStale(true); setStatusError(''); void observe(target, epoch); }
    try {
      const result = await client.palaceIndexRecovery({ database, run_id: target, limit: 20,
        ...(nextCursor ? { cursor: nextCursor, snapshot_token: token } : {}) });
      if (!mounted.current || sequence.current !== epoch) return;
      if (!validPage(result, database, target, token)) throw new Error('The host returned an unqualified command list.');
      setRunID(target); setPage(result); setCursor(nextCursor); setHistory(nextHistory);
    } catch (cause) {
      if (mounted.current && sequence.current === epoch) {
        setCurrentStale(true); setPage(null); setCursor(''); setHistory([]); setError(`${errorMessage(cause)} Refresh the list before choosing a command.`);
      }
    } finally {
      working.current = false;
      if (mounted.current && sequence.current === epoch) setBusy(false);
    }
  };

  const replay = async () => {
    if (!client || working.current || blocked || !page || selected === null || !validRecord(page.records[selected], database, runID)) return;
    const record = page.records[selected];
    working.current = true; setBusy(true); setObserving(false); setError(''); setNotice('');
    const epoch = ++sequence.current;
    try {
      const result = await client.palaceIndexReplayRecorded({ database, run_id: runID, record });
      if (!mounted.current || sequence.current !== epoch) return;
      if (result.database !== database || result.run_id !== runID) throw new Error('The host returned an unqualified run observation.');
      setCurrent(result); setCurrentStale(false); setStatusError('');
      setNotice('The saved command was checked. The run state below is the latest returned observation.');
      try { onReplayed(); } catch { if (mounted.current && sequence.current === epoch) setNotice('The saved command was checked, but the surrounding view could not refresh. Refresh it manually.'); }
    } catch (cause) {
      if (mounted.current && sequence.current === epoch) {
        setCurrentStale(true); setPage(null); setSelected(null); setCursor(''); setHistory([]);
        const conflict = typeof cause === 'object' && cause !== null && 'code' in cause && cause.code === 'ERR-COMMIT-CONFLICT';
        setError(conflict ? 'The saved command changed or is missing. The replay was refused without applying it. Refresh the list before choosing a command again.' : `${errorMessage(cause)} The replay outcome is not confirmed. Refresh the list before choosing a command again.`);
      }
    } finally {
      working.current = false;
      if (mounted.current && sequence.current === epoch) setBusy(false);
    }
  };

  const editTarget = (value: string) => {
    sequence.current++; setInput(value); setRunID(''); setPage(null); setCursor(''); setHistory([]);
    setSelected(null); setCurrent(null); setCurrentStale(false); setObserving(false); setStatusError(''); setError(''); setNotice('');
  };
  const canLoad = !!client && !blocked && !busy && input.length > 0 && input === input.trim();
  const canReplay = !!client && !blocked && !busy && page !== null && selected !== null;
  const previous = history.length ? history[history.length - 1] : null;
  return <details className="memoryIndexRecovery">
    <summary>Recover a recorded index command</summary>
    <p>Choose a run and a recorded command explicitly. Records may include commands from other callers; they are not identified as yours.</p>
    <p>A missing record does not prove an action never happened, especially after a restore or an unconfirmed save.</p>
    <div className="memoryIndexRecovery__target">
      <label>Run ID in {database}<input value={input} maxLength={128} disabled={busy} onChange={(event) => editTarget(event.target.value)} /></label>
      <button type="button" aria-disabled={!canLoad} onClick={() => { if (canLoad) void list(input, '', undefined, []); }}>Load recorded commands</button>
    </div>
    {busy && <p role="status">Reading or checking the selected command.</p>}
    {error && <p className="memoryBank__notice memoryBank__notice--error" role="alert">{error}</p>}
    {notice && <p className="memoryBank__notice" role="status">{notice}</p>}
    {observing && <p role="status">Reading the selected run's current state.</p>}
    {statusError && <p role="alert">Current run status is unavailable: {statusError}</p>}
    {current && <p role={currentStale ? 'status' : undefined}>{currentStale ? 'Previously observed run state; refresh required, current status is unconfirmed' : 'Last observed run state'} for database <code>{current.database}</code>, run <code>{current.run_id}</code>: <strong>{current.state}</strong>, attempt {current.attempt}, revision {current.revision}.</p>}
    {page && <>
      <p>Recorded commands for run <code>{runID}</code>, in database <code>{database}</code>. This is a snapshot; the run may have changed since it was read. Selection does not change the run.</p>
      {page.legacy_records_present && <p>Historical records may be omitted because their exact request cannot be established.</p>}
      {page.records.length === 0 ? <p>No records were returned on this page. This does not prove an action never happened.</p> :
        <fieldset className="memoryIndexRecovery__records"><legend>Select one recorded command</legend>
          {page.records.map((record, index) => {
            const id = record.start?.command_id ?? record.control?.command_id ?? '';
            return <label key={`${id}-${index}`}><input type="radio" name={`index-recovery-${database}`} checked={selected === index}
              onChange={() => setSelected(index)} disabled={busy} />
              <span><strong>{record.start ? 'Start' : record.control?.action === 'stop' ? 'Stop' : 'Resume'}</strong> · command <code>{id}</code>
                {record.start ? <> · {record.start.mode}, {record.start.archive}</> : <> · observed attempt {record.control?.expected_attempt}; applied attempt {record.applied_attempt ?? 'not recorded'}</>}</span>
            </label>;
          })}
        </fieldset>}
    </>}
    <div className="memoryBank__pagination">
      <button type="button" aria-disabled={busy || blocked || previous === null || !page} onClick={() => { if (!busy && !blocked && previous !== null && page) void list(runID, previous, previous ? page.snapshot_token : undefined, history.slice(0, -1)); }}>Previous commands</button>
      <button type="button" aria-disabled={busy || blocked || !page?.next_cursor} onClick={() => { if (!busy && !blocked && page?.next_cursor) void list(runID, page.next_cursor, page.snapshot_token, [...history, cursor]); }}>Next commands</button>
    </div>
    <button type="button" aria-disabled={!canReplay} onClick={() => { if (canReplay) void replay(); }}>Replay selected recorded command</button>
    <p>The host verifies that this exact record still exists. A replay reports the current run state; it does not establish who originally sent the command.</p>
  </details>;
}
