import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { WorkerRosterPage } from '../bridge/workerRosterClient';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import { childStopNotice } from './boardWork';

type ScopedPage = { readonly client: HostClient; readonly scope: string; readonly page: WorkerRosterPage; readonly loadedPages: number };
type ScopedError = { readonly client: HostClient; readonly scope: string; readonly message: string };

function mergeRows(current: readonly WorkerRosterRow[], incoming: readonly WorkerRosterRow[]): WorkerRosterRow[] {
  const rows = [...current]; const positions = new Map(rows.map((row, index) => [row.work_origin_id, index]));
  for (const row of incoming) {
    const position = positions.get(row.work_origin_id);
    if (position === undefined) { positions.set(row.work_origin_id, rows.length); rows.push(row); }
    else rows[position] = row;
  }
  return rows;
}

function failureMessage(cause: unknown, fallback: string): string {
  if (cause !== null && typeof cause === 'object' && 'message' in cause && typeof cause.message === 'string') return cause.message;
  if (cause instanceof Error) return cause.message;
  return fallback;
}

export function useWorkerRoster(client: HostClient, enabled: boolean, parentConversationId?: string) {
  const scope = parentConversationId ?? '';
  const [snapshot, setSnapshot] = useState<ScopedPage>();
  const [errorState, setErrorState] = useState<ScopedError>();
  const [stopErrorState, setStopErrorState] = useState<ScopedError>();
  const [busy, setBusy] = useState(''); const [loadingMore, setLoadingMore] = useState(false);
  const snapshotRef = useRef(snapshot); snapshotRef.current = snapshot;
  const requestSequence = useRef(0);
  const loadingMoreRef = useRef(false);
  const loadingMoreToken = useRef(0);
  const refreshingRef = useRef(false);
  const refreshToken = useRef(0);
  const page = snapshot?.client === client && snapshot.scope === scope ? snapshot.page : undefined;
  const readError = errorState?.client === client && errorState.scope === scope ? errorState.message : '';
  const stopError = stopErrorState?.client === client && stopErrorState.scope === scope ? stopErrorState.message : '';
  const error = [stopError, readError].filter(Boolean).join(' ');

  useLayoutEffect(() => {
    requestSequence.current += 1;
    loadingMoreToken.current += 1; refreshToken.current += 1; refreshingRef.current = false;
    loadingMoreRef.current = false;
    setSnapshot(undefined); setErrorState(undefined); setStopErrorState(undefined); setLoadingMore(false); setBusy('');
  }, [client, scope]);

  const refresh = useCallback(async () => {
    if (loadingMoreRef.current || refreshingRef.current) return;
    refreshingRef.current = true; const token = ++refreshToken.current;
    const sequence = ++requestSequence.current;
    try {
      const previous = snapshotRef.current?.client === client && snapshotRef.current.scope === scope ? snapshotRef.current : undefined;
      const targetPages = Math.max(1, previous?.loadedPages ?? 1);
      let cursor: string | undefined; let latest: WorkerRosterPage | undefined; let rows: WorkerRosterRow[] = []; let loadedPages = 0;
      while (loadedPages < targetPages) {
        const next = await client.readWorkerRoster(cursor, parentConversationId);
        if (requestSequence.current !== sequence) return;
        latest = next; rows = mergeRows(rows, next.rows); loadedPages += 1;
        if (!next.next_cursor) break;
        cursor = next.next_cursor;
      }
      if (latest && requestSequence.current === sequence) {
        setSnapshot({ client, scope, loadedPages, page: { ...latest, rows } }); setErrorState(undefined);
      }
    } catch (cause) {
      if (requestSequence.current === sequence) setErrorState({ client, scope, message: failureMessage(cause, 'Could not read spawned workers.') });
    } finally {
      if (refreshToken.current === token) refreshingRef.current = false;
    }
  }, [client, parentConversationId, scope]);

  const loadMore = useCallback(async () => {
    const current = snapshotRef.current;
    const cursor = current?.client === client && current.scope === scope ? current.page.next_cursor : undefined;
    if (!cursor || loadingMoreRef.current) return;
    const token = ++loadingMoreToken.current;
    const sequence = ++requestSequence.current; loadingMoreRef.current = true; setLoadingMore(true);
    try {
      const next = await client.readWorkerRoster(cursor, parentConversationId);
      if (requestSequence.current === sequence) setSnapshot((latest) => latest?.client === client && latest.scope === scope
        ? { ...latest, page: { ...next, rows: mergeRows(latest.page.rows, next.rows) }, loadedPages: latest.loadedPages + 1 } : latest);
      if (requestSequence.current === sequence) setErrorState(undefined);
    } catch (cause) {
      if (requestSequence.current === sequence) setErrorState({ client, scope, message: failureMessage(cause, 'Could not read more spawned workers.') });
    } finally {
      if (loadingMoreToken.current === token) { loadingMoreRef.current = false; setLoadingMore(false); }
    }
  }, [client, parentConversationId, scope]);

  useEffect(() => {
    if (!enabled) return;
    // Spawned workers are child job files plus the work they drive.
    return subscribePushedRead(client, ['jobs', 'global_work'], refresh, { minGapMs: 1000 });
  }, [client, enabled, refresh]);

  const stop = useCallback(async (row: WorkerRosterRow) => {
    setBusy(row.work_origin_id);
    try {
      const notice = childStopNotice(await client.stopChild(row.work_origin_id, row.operation_id));
      if (notice) setStopErrorState({ client, scope, message: notice });
      await refresh();
    } catch (cause) { setStopErrorState({ client, scope, message: failureMessage(cause, 'Stop request could not be settled.') }); }
    finally { setBusy(''); }
  }, [client, refresh, scope]);

  return { rows: page?.rows ?? [], loaded: page !== undefined, loadingNote: page?.loading ? page.loading_note || 'Child agents are still loading.' : '', error, dismissError: () => { setErrorState(undefined); setStopErrorState(undefined); }, refresh, loadMore,
    hasMore: Boolean(page?.next_cursor), loadingMore, stop, busy };
}
