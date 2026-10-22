import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { SurfaceEndpoint } from '../bridge/conversationWire';
import type { ReviewCommand, ReviewProposal } from '../bridge/reviewWire';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { isUnresolved, type ReviewJournalAction, type ReviewJournalEntry } from './reviewJournalCodec';
import { isReviewJournalKey, loadReviewJournal, removeReviewRecord, saveReviewReceipt, saveReviewRequest } from './reviewJournalStore';
import { createReviewPageHistory, transmitReviewCommand } from './reviewCommandTransmission';

export type { ReviewJournalAction, ReviewJournalEntry } from './reviewJournalCodec';
export { isUnresolved } from './reviewJournalCodec';
export interface ReviewIntent { readonly action: ReviewJournalAction; readonly proposal: Pick<ReviewProposal, 'proposal_id' | 'revision' | 'digest'>; readonly path?: string; readonly location_id?: string; readonly feedback?: string }
interface Loaded { readonly principal: string; readonly entries: readonly ReviewJournalEntry[]; readonly error: string }
const messageOf = (cause: unknown) => cause instanceof Error ? cause.message : 'Optional local review history is unavailable.';
const note = (stage: string, command: ReviewCommand, runId: string, outcome: string) =>
  recordDiagnosticMetadata(`review.command.${stage}`, { action: command.action, command_id: command.command_id, proposal_id: command.proposal_id, run_id: runId, outcome });

/** Optional per-page/history records. Admission and durable replay belong to the host. */
export function useReviewCommandJournal(client: HostClient, principal: string | undefined, endpoint?: SurfaceEndpoint) {
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const memory = useRef(createReviewPageHistory());
  const errors = useRef(new Map<string, string>());
  const endpointKey = endpoint && principal && endpoint.principal_id === principal ? `${endpoint.endpoint_id}:${endpoint.endpoint_generation}:${principal}` : '';
  const live = useRef({ principal, endpointKey }); live.current = { principal, endpointKey };
  const current = loaded?.principal === principal ? loaded : null;
  const entries = current?.entries ?? EMPTY;
  const reload = useCallback((forPrincipal: string) => {
    const records = new Map<string, ReviewJournalEntry>();
    let error = errors.current.get(forPrincipal) ?? '';
    try {
      const saved = loadReviewJournal(forPrincipal);
      for (const entry of saved.entries) records.set(entry.command.command_id, entry);
      if (saved.issues.length) error = saved.issues.join(' ');
    }
    catch (cause) { error = messageOf(cause); }
    for (const entry of memory.current.entries(forPrincipal)) records.set(entry.command.command_id, entry);
    if (live.current.principal === forPrincipal) setLoaded({ principal: forPrincipal,
      entries: [...records.values()].sort((left, right) => left.command.command_id.localeCompare(right.command.command_id)), error });
  }, []);
  useEffect(() => { if (principal) reload(principal); else setLoaded(null); }, [principal, reload]);
  useEffect(() => {
    if (!principal) return;
    const observe = (event: StorageEvent) => { if (event.storageArea === window.localStorage && isReviewJournalKey(event.key, principal)) reload(principal); };
    window.addEventListener('storage', observe); return () => window.removeEventListener('storage', observe);
  }, [principal, reload]);

  const transmit = useCallback((command: ReviewCommand, runId: string) => {
    const captured = live.current.principal ?? '';
    const historyFailed = (cause: unknown) => { errors.current.set(captured, messageOf(cause)); note('history', command, runId, 'optional_storage_unavailable'); reload(captured); };
    return transmitReviewCommand(client, command, runId, { principal: captured, endpointKey: live.current.endpointKey }, {
      remember: (entry) => {
        memory.current.remember(entry);
        // Publish the exact in-page record before an optional storage write can fail.
        reload(captured);
        try {
          saveReviewRequest(entry);
          if (entry.receipt) saveReviewReceipt(captured, entry.command.command_id, entry.receipt);
          errors.current.delete(captured); reload(captured);
        } catch (cause) { historyFailed(cause); }
      },
      failed: historyFailed,
      note: (stage, outcome) => note(stage, command, runId, outcome),
    });
  }, [client, reload]);
  const submit = useCallback((intent: ReviewIntent, runId: string) => transmit({ command_id: crypto.randomUUID(), proposal_id: intent.proposal.proposal_id,
    revision: intent.proposal.revision, digest: intent.proposal.digest, action: intent.action,
    ...(intent.path === undefined ? {} : { path: intent.path }), ...(intent.location_id === undefined ? {} : { location_id: intent.location_id }),
    ...(intent.feedback === undefined ? {} : { feedback: intent.feedback }) }, runId), [transmit]);
  const retry = useCallback((entry: ReviewJournalEntry) => {
    if (entry.principal_id !== live.current.principal) return Promise.reject(new Error('The saved request belongs to another principal. Nothing was sent.'));
    return transmit(entry.command, entry.run_id);
  }, [transmit]);
  const clear = useCallback(async (entry: ReviewJournalEntry) => {
    const captured = live.current.principal;
    if (!captured || entry.principal_id !== captured) throw new Error('The saved request belongs to another principal and was not cleared.');
    memory.current.forget(entry);
    try { removeReviewRecord(entry); errors.current.delete(captured); }
    catch (cause) { errors.current.set(captured, messageOf(cause)); }
    recordDiagnosticMetadata('review.command.cleared', { action: entry.action, command_id: entry.command.command_id, proposal_id: entry.proposal_id,
      run_id: entry.run_id, outcome: isUnresolved(entry) ? 'cleared_unresolved_local_history' : 'cleared_local_history' });
    reload(captured);
  }, [reload]);
  const find = useCallback((proposalId: string, action: ReviewJournalAction) => entries.filter((entry) => entry.proposal_id === proposalId && entry.action === action), [entries]);
  const pending = useCallback((proposalId: string, action: ReviewJournalAction) => entries.find((entry) => entry.proposal_id === proposalId && entry.action === action && isUnresolved(entry)), [entries]);
  return useMemo(() => ({ entries, qualified: endpointKey !== '', storageError: current?.error ?? '', find, pending, submit, retry, clear }),
    [clear, current?.error, endpointKey, entries, find, pending, retry, submit]);
}
const EMPTY: readonly ReviewJournalEntry[] = [];
export type ReviewCommandJournal = ReturnType<typeof useReviewCommandJournal>;
