import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { GraphMutation, GraphReceipt } from '../bridge/palaceGraphMutationRequests';
import { persistPendingGraphMutation, readPendingGraphMutation, retirePendingGraphMutation } from './graphMutationRecovery';
import type { GraphPage } from '../bridge/palaceGraphRequests';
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
}

const initialDraft = (): GraphEditorDraft => ({ targetText: '', relation: 'relates_to', strength: '1', bidirectional: false });
const commandID = (): string => globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`;
const bytes = (value: string): number => new TextEncoder().encode(value).length;
const codeOf = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : '';
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The relationship change could not be confirmed.';
const invalid = (message: string): never => { throw new Error(`Invalid Palace relationship: ${message}`); };

export function useMemoryGraphMutationController(client: HostClient | null, memory: MemoryBankController, enabled: boolean, principal: string | undefined): MemoryGraphMutationController {
  const [busy, setBusy] = useState(false); const [pendingMutation, setPendingMutation] = useState<GraphMutation | null>(null);
  const [receipt, setReceipt] = useState<GraphReceipt | null>(null); const [error, setError] = useState<string | null>(null);
  const [draft, setDraftState] = useState<GraphEditorDraft>(initialDraft); const [formError, setFormError] = useState<string | null>(null);
  const [retryAttempt, setRetryAttempt] = useState(0);
  const mounted = useRef(true); const inFlight = useRef(false); const pendingRef = useRef<{ payload: GraphMutation; raw: string } | null>(null);
  const principalRef = useRef(principal); const generationRef = useRef(0);
  if (principalRef.current !== principal) { principalRef.current = principal; generationRef.current += 1; }
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const setPending = useCallback((next: { payload: GraphMutation; raw: string } | null) => {
    pendingRef.current = next; if (mounted.current) setPendingMutation(next?.payload ?? null);
  }, []);
  const execute = useCallback(async (pending: { payload: GraphMutation; raw: string }, owner: string | undefined, generation: number): Promise<GraphReceipt> => {
    if (!client || inFlight.current) throw new Error('A relationship change is already in progress.');
    inFlight.current = true; if (mounted.current) { setBusy(true); setError(null); }
    const active = (): boolean => mounted.current && generationRef.current === generation;
    try {
      const result = await client.palaceGraphMutate(pending.payload);
      if (owner && pending.raw) { try { retirePendingGraphMutation(owner, pending.raw); } catch { /* The host receipt is authoritative. */ } }
      if (active()) { setPending(null); setReceipt(result); setFormError(null); setRetryAttempt(0); }
      return result;
    } catch (cause) {
      const definite = codeOf(cause) === 'ERR-PROTOCOL-UNQUALIFIED' || messageOf(cause).startsWith('Invalid Palace relationship');
      if (definite && owner && pending.raw) { try { retirePendingGraphMutation(owner, pending.raw); } catch { /* Keep the host cause visible. */ } }
      if (active()) { setError(messageOf(cause)); if (definite) setPending(null); else setRetryAttempt((n) => n + 1); }
      throw cause;
    } finally { inFlight.current = false; if (active()) setBusy(false); }
  }, [client, setPending]);
  useEffect(() => {
    setPending(null); setReceipt(null); setError(null); setFormError(null); setDraftState(initialDraft()); setRetryAttempt(0);
    if (!principal) return;
    try { const saved = readPendingGraphMutation(principal); if (saved) setPending(saved); }
    catch (cause) { setError(`The previous relationship change could not be checked locally: ${messageOf(cause)}`); }
  }, [principal, setPending]);
  // Lost replies retry with the same command ID. The native receipt protects
  // against double application; the user never has to manage the retry.
  useEffect(() => {
    const pending = pendingRef.current;
    if (!enabled || !client || !pending || retryAttempt > 4) return;
    const timer = setTimeout(() => { if (!inFlight.current && pendingRef.current === pending) void execute(pending, principal, generationRef.current).catch(() => undefined); }, Math.min(8000, 500 * 2 ** retryAttempt));
    return () => clearTimeout(timer);
  }, [client, enabled, execute, pendingMutation, principal, retryAttempt]);
  const setDraft = useCallback((patch: Partial<GraphEditorDraft>) => setDraftState((current) => ({ ...current, ...patch })), []);
  const observePage = useCallback((_page: Pick<GraphPage, 'database' | 'memory' | 'graph_revision'>) => undefined, []);
  const submit = useCallback(async (input: GraphMutationInput): Promise<GraphReceipt> => {
    if (!enabled || !client || !memory.database) invalid('the graph service or database is unavailable.');
    if (inFlight.current) invalid('a relationship change is already in progress.');
    if (pendingRef.current) await execute(pendingRef.current, principal, generationRef.current);
    if (memory.dirty) invalid('save or discard the memory draft first.');
    const source = memory.selectedID; if (source === null || !Number.isSafeInteger(source) || source < 1) invalid('the selected source memory is unavailable.');
    if (!Number.isSafeInteger(input.target_id) || input.target_id < 1) invalid('target ID must be positive.');
    const relation = input.relation_type; if (!relation.trim() || bytes(relation) > 256) invalid('relation must be nonblank and at most 256 UTF-8 bytes.');
    let payload: GraphMutation;
    if (input.action === 'link') { if (!Number.isFinite(input.strength) || input.strength < 0) invalid('link strength must be finite and nonnegative.'); payload = { command_id: commandID(), database: memory.database, action: 'link', source_id: source!, target_id: input.target_id, relation_type: relation, strength: input.strength, bidirectional: input.bidirectional }; }
    else { if (!Number.isSafeInteger(input.source_id) || input.source_id < 1) invalid('unlink source ID must be positive.'); payload = { command_id: commandID(), database: memory.database, action: 'unlink', source_id: input.source_id, target_id: input.target_id, relation_type: relation, bidirectional: input.bidirectional }; }
    let raw = ''; if (principal) { try { raw = persistPendingGraphMutation(principal, payload); } catch (cause) { setError(`Local recovery is unavailable: ${messageOf(cause)}. The relationship will still be sent.`); } }
    const pending = { payload, raw }; setPending(pending); return execute(pending, principal, generationRef.current);
  }, [client, enabled, execute, memory.database, memory.dirty, memory.selectedID, principal, setPending]);
  return { busy, crossTargetBusy: busy, pendingMutation, receipt, error, draft, formError, setDraft, setFormError, observePage, submit };
}
