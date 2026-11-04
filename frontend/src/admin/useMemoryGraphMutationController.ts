import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceGraphMutation as GraphMutation, PalaceGraphReceipt as GraphReceipt } from '../bridge/generated/palace.gen';
import { persistPendingGraphMutation, readPendingGraphMutation, retirePendingGraphMutation } from './graphMutationRecovery';
import type { PalaceGraphPage as GraphPage } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';

export type GraphMutationInput =
  | { readonly action: 'link'; readonly target_id: number; readonly relation_type: string; readonly strength: number; readonly bidirectional: boolean }
  | { readonly action: 'unlink'; readonly source_id: number; readonly target_id: number; readonly relation_type: string; readonly bidirectional: boolean };
export interface GraphEditorDraft { readonly targetText: string; readonly relation: string; readonly strength: string; readonly bidirectional: boolean }
export interface MemoryGraphMutationController {
  readonly busy: boolean; readonly crossTargetBusy: boolean; readonly pendingMutation: GraphMutation | null;
  readonly receipt: GraphReceipt | null; readonly error: string | null;
  readonly draft: GraphEditorDraft; readonly formError: string | null; readonly setDraft: (patch: Partial<GraphEditorDraft>) => void;
  readonly setFormError: (value: string | null) => void; readonly observePage: (page: Pick<GraphPage, 'database' | 'memory' | 'graph_revision'>) => void;
  readonly submit: (input: GraphMutationInput) => Promise<GraphReceipt>;
  /** The operator's Retry of an unconfirmed change: resends the same command id, which the host applies at most once. */
  readonly retry: () => void;
}

const initialDraft = (): GraphEditorDraft => ({ targetText: '', relation: 'relates_to', strength: '1', bidirectional: false });
const commandID = (): string => globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`;
const bytes = (value: string): number => new TextEncoder().encode(value).length;
const codeOf = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : '';
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The relationship change could not be confirmed.';
const invalid = (message: string): never => { throw new Error(`Invalid Palace relationship: ${message}`); };

export function useMemoryGraphMutationController(client: HostClient | null, memory: MemoryBankController, enabled: boolean): MemoryGraphMutationController {
  const [busy, setBusy] = useState(false); const [pendingMutation, setPendingMutation] = useState<GraphMutation | null>(null);
  const [receipt, setReceipt] = useState<GraphReceipt | null>(null); const [error, setError] = useState<string | null>(null);
  const [draft, setDraftState] = useState<GraphEditorDraft>(initialDraft); const [formError, setFormError] = useState<string | null>(null);
  const mounted = useRef(true); const inFlight = useRef(false); const pendingRef = useRef<{ payload: GraphMutation; raw: string } | null>(null);
  const generationRef = useRef(0);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const setPending = useCallback((next: { payload: GraphMutation; raw: string } | null) => {
    pendingRef.current = next; if (mounted.current) setPendingMutation(next?.payload ?? null);
  }, []);
  const execute = useCallback(async (pending: { payload: GraphMutation; raw: string }, generation: number): Promise<GraphReceipt> => {
    if (!client || inFlight.current) throw new Error('A relationship change is already in progress.');
    inFlight.current = true; if (mounted.current) { setBusy(true); setError(null); }
    const active = (): boolean => mounted.current && generationRef.current === generation;
    try {
      const result = await client.palaceGraphMutate(pending.payload);
      if (pending.raw) { try { retirePendingGraphMutation(); } catch { /* The host receipt is authoritative. */ } }
      if (active()) { setPending(null); setReceipt(result); setFormError(null); }
      return result;
    } catch (cause) {
      const definite = codeOf(cause) === 'ERR-PROTOCOL-UNQUALIFIED' || messageOf(cause).startsWith('Invalid Palace relationship');
      if (definite && pending.raw) { try { retirePendingGraphMutation(); } catch { /* Keep the host cause visible. */ } }
      if (active()) { setError(messageOf(cause)); if (definite) setPending(null); }
      void client.uiEvent({ level: 'warn', event: `palace.graph_${pending.payload.action}_failed`, surface: 'admin', cause: messageOf(cause).slice(0, 200),
        fields: { definite, command_id: pending.payload.command_id } }).catch(() => undefined);
      throw cause;
    } finally { inFlight.current = false; if (active()) setBusy(false); }
  }, [client, setPending]);
  useEffect(() => {
    setPending(null); setReceipt(null); setError(null); setFormError(null); setDraftState(initialDraft());
    try { const saved = readPendingGraphMutation(); if (saved) setPending(saved); }
    catch (cause) { setError(`The previous relationship change could not be checked locally: ${messageOf(cause)}`); }
  }, [setPending]);
  // A lost reply is never resent on its own: the operator's Retry (retry()) resends the same command ID, and the native receipt
  // protects against double application.
  const retry = useCallback((): void => {
    const pending = pendingRef.current;
    if (!enabled || !client || !pending || inFlight.current) return;
    void execute(pending, generationRef.current).catch(() => undefined);
  }, [client, enabled, execute]);
  const setDraft = useCallback((patch: Partial<GraphEditorDraft>) => setDraftState((current) => ({ ...current, ...patch })), []);
  const observePage = useCallback((_page: Pick<GraphPage, 'database' | 'memory' | 'graph_revision'>) => undefined, []);
  const submit = useCallback(async (input: GraphMutationInput): Promise<GraphReceipt> => {
    if (!enabled || !client || !memory.database) invalid('the graph service or database is unavailable.');
    if (inFlight.current) invalid('a relationship change is already in progress.');
    if (pendingRef.current) await execute(pendingRef.current, generationRef.current);
    if (memory.dirty) invalid('save or discard the memory draft first.');
    const source = memory.selectedID; if (source === null || !Number.isSafeInteger(source) || source < 1) invalid('the selected source memory is unavailable.');
    if (!Number.isSafeInteger(input.target_id) || input.target_id < 1) invalid('target ID must be positive.');
    const relation = input.relation_type; if (!relation.trim() || bytes(relation) > 256) invalid('relation must be nonblank and at most 256 UTF-8 bytes.');
    let payload: GraphMutation;
    if (input.action === 'link') { if (!Number.isFinite(input.strength) || input.strength < 0) invalid('link strength must be finite and nonnegative.'); payload = { command_id: commandID(), database: memory.database, action: 'link', source_id: source!, target_id: input.target_id, relation_type: relation, strength: input.strength, bidirectional: input.bidirectional }; }
    else { if (!Number.isSafeInteger(input.source_id) || input.source_id < 1) invalid('unlink source ID must be positive.'); payload = { command_id: commandID(), database: memory.database, action: 'unlink', source_id: input.source_id, target_id: input.target_id, relation_type: relation, bidirectional: input.bidirectional }; }
    let raw = ''; try { raw = persistPendingGraphMutation(payload); } catch (cause) { setError(`Local recovery is unavailable: ${messageOf(cause)}. The relationship will still be sent.`); }
    const pending = { payload, raw }; setPending(pending); return execute(pending, generationRef.current);
  }, [client, enabled, execute, memory.database, memory.dirty, memory.selectedID, setPending]);
  return { busy, crossTargetBusy: busy, pendingMutation, receipt, error, draft, formError, setDraft, setFormError, observePage, submit, retry };
}
