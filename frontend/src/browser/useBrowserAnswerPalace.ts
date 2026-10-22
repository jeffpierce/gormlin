import { useCallback, useEffect, useRef, useState } from 'react';
import type { BrowserControlApi } from './browserControl';
import type { BrowserAnswerPalacePayload, BrowserAnswerPalaceReceipt, BrowserAnswerPalaceState as PalaceStatus } from './browserSchemas';
import { readAnswerPalace } from './browserPalaceState';
import type { BrowserAnswerTab } from './browserAnswerModel';

export interface BrowserAnswerPalaceViewState {
  readonly state: PalaceStatus | 'unknown';
  readonly receipt?: BrowserAnswerPalaceReceipt;
  readonly error: string;
  readonly busy: boolean;
}
interface PalaceArgs {
  readonly activeAnswerId: string | null;
  readonly tabs: readonly BrowserAnswerTab[];
  readonly browser: BrowserControlApi;
  readonly ensureReference: (tab: BrowserAnswerTab) => Promise<boolean>;
}
function trusted(value: BrowserAnswerPalacePayload): BrowserAnswerPalacePayload {
  return value.state === 'saved' && value.receipt === undefined
    ? { ...value, state: 'pending', error: value.error || 'Palace verification receipt was not observed.' } : value;
}
function complete(tab: BrowserAnswerTab): boolean {
  return ['completed', 'succeeded', 'success'].includes(tab.state.trim().toLowerCase()) && tab.operationId !== '';
}

export function useBrowserAnswerPalace({ activeAnswerId, tabs, browser, ensureReference }: PalaceArgs) {
  const [results, setResults] = useState<ReadonlyMap<string, BrowserAnswerPalacePayload>>(new Map());
  const [errors, setErrors] = useState<ReadonlyMap<string, string>>(new Map());
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const epochs = useRef(new Map<string, number>());
  const activeRef = useRef(activeAnswerId); activeRef.current = activeAnswerId;
  const tabsRef = useRef(tabs); tabsRef.current = tabs;
  const stateRef = useRef(browser.state); stateRef.current = browser.state;
  const controlRef = useRef(browser.control); controlRef.current = browser.control;
  const actions = useRef(new Map<string, Promise<boolean>>());
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);

  const nextEpoch = (answerId: string): number => {
    const value = (epochs.current.get(answerId) ?? 0) + 1; epochs.current.set(answerId, value); return value;
  };
  const query = useCallback((tab: BrowserAnswerTab): void => {
    const target = stateRef.current.target_id; const generation = stateRef.current.generation;
    if (!complete(tab) || target === null || generation === null || actions.current.has(tab.answerId)) return;
    const epoch = nextEpoch(tab.answerId);
    setResults((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
    setErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
    void controlRef.current('answer_palace_state', undefined, { answer_id: tab.answerId }).then((reply) => {
      const current = tabsRef.current.find((item) => item.answerId === tab.answerId);
      if (!mounted.current || epochs.current.get(tab.answerId) !== epoch || activeRef.current !== tab.answerId || stateRef.current.target_id !== target
        || stateRef.current.generation !== generation || current?.operationId !== tab.operationId || current?.conversationId !== tab.conversationId) return;
      const result = readAnswerPalace(reply.answer_palace);
      if (result !== null && result.answer_id === tab.answerId && result.source.operation_id === tab.operationId && result.source.conversation_id === tab.conversationId) {
        setResults((previous) => new Map(previous).set(tab.answerId, trusted(result)));
        setErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
      } else setErrors((previous) => new Map(previous).set(tab.answerId, reply.error ?? reply.error_code ?? 'Palace state could not be read.'));
    }).catch((cause: unknown) => {
      if (!mounted.current || epochs.current.get(tab.answerId) !== epoch || activeRef.current !== tab.answerId || stateRef.current.target_id !== target || stateRef.current.generation !== generation) return;
      setErrors((previous) => new Map(previous).set(tab.answerId, cause instanceof Error ? cause.message : 'Palace state could not be read.'));
    });
  }, []);

  const save = useCallback((tab: BrowserAnswerTab): Promise<boolean> => {
    const existing = actions.current.get(tab.answerId); if (existing) return existing;
    if (!complete(tab)) return Promise.resolve(false);
    const target = stateRef.current.target_id; const generation = stateRef.current.generation;
    if (target === null || generation === null) return Promise.resolve(false);
    const epoch = nextEpoch(tab.answerId);
    setBusy((previous) => new Set(previous).add(tab.answerId));
    setErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
    const pending = ensureReference(tab).then((ready) => {
      if (!ready) throw new Error('Answer reference is not persisted yet. Retry saving the answer first.');
      const current = tabsRef.current.find((item) => item.answerId === tab.answerId);
      if (!mounted.current || epochs.current.get(tab.answerId) !== epoch || stateRef.current.target_id !== target || stateRef.current.generation !== generation
        || current?.operationId !== tab.operationId || current?.conversationId !== tab.conversationId) throw new Error('The Browser target changed before saving. Retry on the retained answer.');
      return controlRef.current('save_answer_palace', undefined, { answer_id: tab.answerId }).then((reply) => {
        const current = tabsRef.current.find((item) => item.answerId === tab.answerId);
        if (!mounted.current || epochs.current.get(tab.answerId) !== epoch || stateRef.current.target_id !== target
          || stateRef.current.generation !== generation || current?.operationId !== tab.operationId || current?.conversationId !== tab.conversationId) return false;
        const result = readAnswerPalace(reply.answer_palace);
        if (result !== null && result.answer_id === tab.answerId && result.source.operation_id === tab.operationId && result.source.conversation_id === tab.conversationId) {
          const observed = trusted(result); setResults((previous) => new Map(previous).set(tab.answerId, observed));
          if (observed.state === 'failed' || observed.state === 'unavailable') setErrors((previous) => new Map(previous).set(tab.answerId, observed.error || 'Palace could not save this answer.'));
          else setErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
          return observed.state === 'saved' && observed.receipt !== undefined;
        }
        setErrors((previous) => new Map(previous).set(tab.answerId, reply.error ?? reply.error_code ?? 'Palace save could not be confirmed.')); return false;
      });
    }).catch((cause: unknown) => {
      if (mounted.current && epochs.current.get(tab.answerId) === epoch) setErrors((previous) => new Map(previous).set(tab.answerId, cause instanceof Error ? cause.message : 'Palace save could not be confirmed.'));
      return false;
    }).finally(() => {
      actions.current.delete(tab.answerId);
      if (mounted.current) setBusy((previous) => { const next = new Set(previous); next.delete(tab.answerId); return next; });
    });
    actions.current.set(tab.answerId, pending); return pending;
  }, [ensureReference]);

  const selected = activeAnswerId === null ? undefined : tabs.find((item) => item.answerId === activeAnswerId);
  useEffect(() => { if (selected && complete(selected)) query(selected); }, [activeAnswerId, selected?.answerId, selected?.operationId, selected?.conversationId, selected?.state, browser.state.target_id, browser.state.generation, query]);
  const saveSelected = useCallback((): void => {
    const tab = tabsRef.current.find((item) => item.answerId === activeRef.current); if (!tab) return;
    void save(tab);
  }, [save]);
  const palaceFor = useCallback((answerId: string): BrowserAnswerPalaceViewState => ({
    state: errors.has(answerId) ? 'failed' : results.get(answerId)?.state ?? 'unknown', receipt: errors.has(answerId) ? undefined : results.get(answerId)?.receipt,
    error: errors.get(answerId) || results.get(answerId)?.error || '', busy: busy.has(answerId),
  }), [busy, errors, results]);
  return { palaceFor, saveSelected };
}
