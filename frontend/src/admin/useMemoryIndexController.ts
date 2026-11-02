import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { PALACE_INDEX_PAGE_SIZE } from '../bridge/palaceConstants';
import type { PalaceArchive as PalaceIndexArchive, PalaceIndexAction, PalaceIndexControl, PalaceIndexMode, PalaceIndexRun, PalaceIndexStart, PalaceIndexStatus } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';

export interface MemoryIndexController {
  readonly archive: PalaceIndexArchive;
  readonly mode: PalaceIndexMode;
  readonly setMode: (value: PalaceIndexMode) => void;
  readonly status: PalaceIndexStatus | null;
  readonly loading: boolean;
  readonly busy: boolean;
  readonly error: string | null;
  readonly pending: PalaceIndexStart | PalaceIndexControl | null;
  readonly refresh: () => void;
  readonly loadIssues: (offset: number) => void;
  readonly start: () => void;
  readonly stop: () => void;
  readonly resume: () => void;
  readonly retry: () => void;
  readonly crossTargetBusy: boolean;
}

const message = (cause: unknown, fallback: string): string => cause instanceof Error && cause.message ? cause.message : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : fallback;
const errorCode = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : '';
const commandID = (): string => { const value = globalThis.crypto?.randomUUID?.(); if (!value) throw new Error('Secure index command IDs are unavailable.'); return value; };
const isLive = (run: PalaceIndexRun | null): boolean => run !== null && ['queued', 'running', 'stopping'].includes(run.state);
const isResumable = (run: PalaceIndexRun | null): boolean => run !== null && ['stopped', 'interrupted', 'completed_errors'].includes(run.state);
const isDefinitive = (cause: unknown): boolean => errorCode(cause).startsWith('ERR-');

export function useMemoryIndexController(client: HostClient | null, memory: MemoryBankController, enabled: boolean): MemoryIndexController {
  const [mode, setMode] = useState<PalaceIndexMode>('missing');
  const [status, setStatus] = useState<PalaceIndexStatus | null>(null);
  const [issueOffset, setIssueOffset] = useState(0);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [readError, setReadError] = useState<string | null>(null);
  const [pending, setPending] = useState<PalaceIndexStart | PalaceIndexControl | null>(null);
  const [pollKick, setPollKick] = useState(0);
  const mounted = useRef(true);
  const statusRef = useRef<PalaceIndexStatus | null>(null);
  const pendingRef = useRef<PalaceIndexStart | PalaceIndexControl | null>(null);
  const databaseRef = useRef(memory.database);
  const issueOffsetRef = useRef(0);
  const readSequence = useRef(0);
  const commandBusy = useRef(false);
  databaseRef.current = memory.database;
  issueOffsetRef.current = issueOffset;
  statusRef.current = status;

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; readSequence.current += 1; }; }, []);
  useEffect(() => { readSequence.current += 1; statusRef.current = null; setStatus(null); setIssueOffset(0); issueOffsetRef.current = 0; setError(null); setReadError(null); setLoading(false); }, [memory.database]);

  const read = useCallback(async (offset = issueOffsetRef.current): Promise<void> => {
    const database = databaseRef.current;
    if (!client || !enabled || !database) return;
    const sequence = ++readSequence.current;
    setLoading(true);
    try {
      let next = await client.palaceIndexStatus({ database, issue_offset: offset });
      if (offset > 0 && next.run && offset >= next.run.issue_total) {
        next = await client.palaceIndexStatus({ database, run_id: next.run.run_id, issue_offset: 0 });
        if (mounted.current && sequence === readSequence.current) { setIssueOffset(0); issueOffsetRef.current = 0; }
      }
      if (!mounted.current || sequence !== readSequence.current || databaseRef.current !== database) return;
      statusRef.current = next;
      setStatus(next);
      setReadError(null);
    } catch (cause) {
      if (mounted.current && sequence === readSequence.current) setReadError(message(cause, 'Index status could not be read; the last observed state is retained.'));
    } finally {
      if (mounted.current && sequence === readSequence.current) setLoading(false);
    }
  }, [client, enabled]);

  const refresh = useCallback(() => { void read(); }, [read]);
  const loadIssues = useCallback((offset: number) => {
    if (!Number.isSafeInteger(offset) || offset < 0 || offset % PALACE_INDEX_PAGE_SIZE !== 0) return;
    issueOffsetRef.current = offset;
    setIssueOffset(offset);
    void read(offset);
  }, [read]);

  useEffect(() => {
    if (!enabled || !client || !memory.database) return;
    let disposed = false;
    let timer: number | undefined;
    const schedule = () => { if (!isLive(statusRef.current?.run ?? null)) return; timer = window.setTimeout(async () => { if (disposed) return; await read(); if (!disposed) schedule(); }, 1500); };
    void read().finally(() => { if (!disposed) schedule(); });
    return () => { disposed = true; if (timer !== undefined) window.clearTimeout(timer); };
  }, [client, enabled, memory.database, pollKick, read]);

  const applyFailure = useCallback((cause: unknown) => {
    if (isDefinitive(cause)) { pendingRef.current = null; setPending(null); }
    setError(message(cause, 'Index operation outcome was not confirmed. Retry with the same command.'));
  }, []);

  const execute = useCallback((payload: PalaceIndexStart | PalaceIndexControl, retrying = false) => {
    if (!client || !enabled || commandBusy.current || (pendingRef.current && (!retrying || pendingRef.current !== payload))) return;
    commandBusy.current = true;
    const targetDatabase = payload.database;
    pendingRef.current = payload;
    setPending(payload);
    setBusy(true);
    setError(null);
    readSequence.current += 1;
    const operation = Promise.resolve().then(() => 'action' in payload ? client.palaceIndexControl(payload) : client.palaceIndexStart(payload));
    void operation.then((next) => {
      if (!mounted.current) return;
      readSequence.current += 1;
      setLoading(false);
      pendingRef.current = null;
      setPending(null);
      if (databaseRef.current !== targetDatabase) { setError('The selected database changed before this command settled; refresh that database to inspect the retained run.'); return; }
      const observation = { database: next.database, run: next };
      statusRef.current = observation;
      setStatus(observation);
      issueOffsetRef.current = 0;
      setIssueOffset(0);
      setError(null);
      setPollKick((value) => value + 1);
    }).catch((cause) => { readSequence.current += 1; if (mounted.current) { setLoading(false); applyFailure(cause); } }).finally(() => { commandBusy.current = false; if (mounted.current) setBusy(false); });
  }, [applyFailure, client, enabled]);

  const start = useCallback(() => {
    const run = statusRef.current?.run ?? null;
    if (!client || !enabled || !memory.database || memory.dirty || pendingRef.current || isLive(run)) return;
    execute({ command_id: commandID(), database: memory.database, archive: memory.archive, mode });
  }, [client, enabled, execute, memory.archive, memory.database, memory.dirty, mode]);
  const control = useCallback((action: PalaceIndexAction) => {
    const run = statusRef.current?.run ?? null;
    if (!client || !enabled || !run || run.database !== databaseRef.current || pendingRef.current) return;
    if (action === 'stop' ? !isLive(run) : !isResumable(run)) return;
    execute({ command_id: commandID(), database: run.database, run_id: run.run_id, expected_attempt: run.attempt, action });
  }, [client, enabled, execute]);
  const retry = useCallback(() => { if (pendingRef.current) execute(pendingRef.current, true); }, [execute]);
  return { archive: memory.archive, mode, setMode, status, loading, busy, error: error ?? readError, pending, refresh, loadIssues, start, stop: () => control('stop'), resume: () => control('resume'), retry, crossTargetBusy: busy || pending !== null };
}
