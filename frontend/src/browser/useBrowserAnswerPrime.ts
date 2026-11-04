import { useCallback, useEffect, useRef, useState } from 'react';
import { pageHostClient, type Accepted } from '../bridge/client';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { BrowserControlApi } from './browserControl';
import type { BrowserAnswerPrimePreparation, BrowserAnswerPrimeState } from '../bridge/generated/browserAnswerPrime.gen';
import type { BrowserAnswerTab } from './browserAnswerModel';

export type BrowserAnswerPrimeStatus = 'loading' | 'not_sent' | 'ready' | 'preparing' | 'sending' | 'sent' | 'failed' | 'interrupted' | 'unavailable';
export interface BrowserAnswerPrimeViewState {
  readonly status: BrowserAnswerPrimeStatus;
  readonly error: string;
  readonly busy: boolean;
  readonly destination: BrowserAnswerPrimeState['destination'] | null;
  readonly operationId: string;
  readonly operationState: string;
  readonly preparation: BrowserAnswerPrimePreparation | null;
}
interface Options {
  readonly activeAnswerId: string | null; readonly tabs: readonly BrowserAnswerTab[]; readonly browser: BrowserControlApi;
  readonly ensureReference: (tab: BrowserAnswerTab) => Promise<boolean>;
  readonly sendPreparedAnswer?: (preparation: BrowserAnswerPrimePreparation) => Promise<Accepted>;
  readonly openConversation?: (conversationId: string) => void | Promise<void>;
  readonly onPrimeObserved?: (state: BrowserAnswerPrimeState) => void | Promise<void>;
}
type Capture = { readonly tab: BrowserAnswerTab; readonly target: string; readonly generation: number; readonly epoch: number };
const empty: BrowserAnswerPrimeViewState = { status: 'loading', error: '', busy: false, destination: null, operationId: '', operationState: '', preparation: null };
const complete = (tab: BrowserAnswerTab): boolean => ['completed', 'succeeded', 'success'].includes(tab.state.trim().toLowerCase()) && tab.text.trim() !== '' && tab.operationId !== '';
function causeText(cause: unknown, fallback: string): string {
  if (cause && typeof cause === 'object' && 'message' in cause && typeof cause.message === 'string') return cause.message;
  return fallback;
}

export function useBrowserAnswerPrime(options: Options) {
  const [views, setViews] = useState<ReadonlyMap<string, BrowserAnswerPrimeViewState>>(new Map());
  const latest = useRef(options); latest.current = options;
  const viewsRef = useRef(views); viewsRef.current = views;
  const epochs = useRef(new Map<string, number>());
  const actions = useRef(new Map<string, Promise<void>>());
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const update = useCallback((id: string, patch: Partial<BrowserAnswerPrimeViewState>): void => {
    if (!mounted.current) return;
    setViews((previous) => new Map(previous).set(id, { ...(previous.get(id) ?? empty), ...patch }));
  }, []);
  const current = useCallback(({ tab, target, generation, epoch }: Capture): boolean => {
    const { tabs, browser } = latest.current;
    return mounted.current && epochs.current.get(tab.answerId) === epoch
      && browser.state.target_id === target && browser.state.generation === generation
      && tabs.some((item) => item.answerId === tab.answerId && item.operationId === tab.operationId && item.conversationId === tab.conversationId);
  }, []);
  const observe = useCallback(async (capture: Capture, prepare: boolean): Promise<BrowserAnswerPrimeState> => {
    const { tab } = capture;
    if (!await latest.current.ensureReference(tab)) throw new Error('The answer reference is not persisted. Retry saving its reference first.');
    if (!current(capture)) throw new Error('The answer or Browser target changed before the status read.');
    const reply = await latest.current.browser.control(prepare ? 'prepare_answer_prime' : 'answer_prime_state', undefined, { answer_id: tab.answerId });
    if (!current(capture)) throw new Error('The answer or Browser target changed during the status read.');
    if (reply.outcome !== 'observed') throw new Error(reply.error || reply.error_code || 'Prime send status could not be read.');
    const state = reply.answer_prime ?? null;
    if (!state || state.answer_id !== tab.answerId || state.source.operation_id !== tab.operationId || state.source.conversation_id !== tab.conversationId)
      throw new Error('Prime send status did not match this retained answer.');
    update(tab.answerId, { status: state.state === 'sent' ? 'sent' : state.preparation ? 'ready' : 'not_sent', error: '',
      destination: state.destination, operationId: state.operation_id ?? '', operationState: state.operation_state ?? '', preparation: state.preparation ?? null });
    if (state.state === 'sent') {
      try { await latest.current.onPrimeObserved?.(state); }
      catch (cause) { if (current(capture)) update(tab.answerId, { error: causeText(cause, 'The send is recorded, but Chat could not refresh its saved state.') }); }
    }
    return state;
  }, [current, update]);
  const run = useCallback((tab: BrowserAnswerTab, send: boolean): void => {
    if (actions.current.has(tab.answerId) || !complete(tab)) return;
    const { target_id: target, generation } = latest.current.browser.state;
    if (target === null || generation === null) { update(tab.answerId, { status: 'unavailable', error: 'The Browser target is not attached.' }); return; }
    const epoch = (epochs.current.get(tab.answerId) ?? 0) + 1; epochs.current.set(tab.answerId, epoch);
    const capture = { tab, target, generation, epoch };
    const priorStatus = viewsRef.current.get(tab.answerId)?.status;
    update(tab.answerId, { busy: true, error: '', ...(send ? { status: 'preparing' as const } : {}) });
    // Register the promise before its body can settle or fail.
    const pending = Promise.resolve().then(async () => {
      let sendInvoked = false;
      try {
        const state = await observe(capture, send);
        if (!send || state.state === 'sent') return;
        const sendPrepared = latest.current.sendPreparedAnswer;
        if (!state.preparation || !sendPrepared) throw new Error('Prime send preparation is unavailable.');
        if (!current(capture) || latest.current.activeAnswerId !== tab.answerId) throw new Error('The selected answer changed before sending.');
        update(tab.answerId, { status: 'sending' });
        sendInvoked = true;
        const accepted = await sendPrepared(state.preparation);
        if (!current(capture)) return;
        if (accepted.state !== 'accepted') {
          const error = causeText(accepted.error, accepted.state === 'held' ? 'The host held this answer send.' : 'The host rejected this answer send.');
          // A competing attempt may already own the one durable admission.
          try { if ((await observe(capture, false)).state === 'sent') return; } catch { /* Preserve the actual refusal. */ }
          if (current(capture)) update(tab.answerId, { status: 'failed', error });
          return;
        }
        if (typeof accepted.operation_id !== 'string' || !accepted.operation_id) throw new Error('The admission reply omitted its operation identity.');
        const observed = await observe(capture, false);
        if (observed.state !== 'sent') throw new Error('The host accepted the send, but its durable link is not observed yet. Recheck send status.');
      } catch (cause) {
        if (current(capture)) update(tab.answerId, { status: sendInvoked || !send && (priorStatus === 'interrupted' || priorStatus === 'sent') ? 'interrupted' : 'failed', error: causeText(cause, 'Prime send status could not be confirmed.') });
      } finally {
        actions.current.delete(tab.answerId);
        const stillSameAnswer = latest.current.tabs.some((item) => item.answerId === tab.answerId && item.operationId === tab.operationId && item.conversationId === tab.conversationId);
        if (!current(capture) && stillSameAnswer) update(tab.answerId, { busy: false, status: sendInvoked ? 'interrupted' : 'loading', error: 'The Browser target changed. Recheck this answer’s send status.' });
        else update(tab.answerId, { busy: false });
      }
    });
    actions.current.set(tab.answerId, pending);
  }, [current, observe, update]);
  const selected = options.tabs.find((tab) => tab.answerId === options.activeAnswerId);
  const completed = selected !== undefined && complete(selected);
  useEffect(() => {
    const tab = latest.current.tabs.find((item) => item.answerId === latest.current.activeAnswerId);
    if (tab && complete(tab)) run(tab, false);
  }, [run, selected?.answerId, selected?.conversationId, selected?.operationId, selected?.state, completed, options.browser.state.target_id, options.browser.state.generation]);
  const selectedView = selected && views.get(selected.answerId);
  useEffect(() => {
    if (!selected || selectedView?.status !== 'sent' || !['accepted', 'started', 'interrupted'].includes(selectedView.operationState)) return;
    // The prime's progress is the destination conversation's own writes (transcript lines and journal frames), so the
    // delivery is observed again whenever that conversation is written to.
    const destination = selectedView.destination?.conversation_id;
    if (!destination) return;
    return subscribePushedRead(pageHostClient(), 'conversation.activity', async () => {
      const tab = latest.current.tabs.find((item) => item.answerId === latest.current.activeAnswerId);
      if (tab) run(tab, false);
    }, { scope: destination, minGapMs: 1000 });
  }, [run, selected?.answerId, selectedView?.status, selectedView?.operationState, selectedView?.destination?.conversation_id]);
  const selectedTab = useCallback(() => latest.current.tabs.find((tab) => tab.answerId === latest.current.activeAnswerId), []);
  const sendSelected = useCallback((): void => { const tab = selectedTab(); if (tab) run(tab, true); }, [run, selectedTab]);
  const retrySelected = useCallback((): void => { const tab = selectedTab(); if (tab) run(tab, viewsRef.current.get(tab.answerId)?.status !== 'interrupted'); }, [run, selectedTab]);
  const openSelected = useCallback((): void => {
    const tab = selectedTab(); const view = tab && viewsRef.current.get(tab.answerId);
    if (!tab || view?.status !== 'sent' || !view.destination) return;
    void Promise.resolve().then(() => latest.current.openConversation?.(view.destination!.conversation_id)).catch((cause) =>
      update(tab.answerId, { error: causeText(cause, 'Prime conversation could not be opened.') }));
  }, [selectedTab, update]);
  const primeFor = useCallback((id: string): BrowserAnswerPrimeViewState => views.get(id) ?? empty, [views]);
  return { primeFor, sendSelected, retrySelected, openSelected };
}
