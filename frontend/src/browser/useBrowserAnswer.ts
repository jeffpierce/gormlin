import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { BrowserControlApi } from './browserControl';
import { useBrowserAnswerPalace, type BrowserAnswerPalaceViewState } from './useBrowserAnswerPalace';
import { useBrowserAnswerPrime, type BrowserAnswerPrimeViewState } from './useBrowserAnswerPrime';
import type { BrowserAnswerPrimePreparation, BrowserAnswerPrimeState } from '../bridge/generated/browserAnswerPrime.gen';
import type { Accepted } from '../bridge/client';
import { answerContent, type BrowserAnswerConversation, type BrowserAnswerRequest, type BrowserAnswerTab } from './browserAnswerModel';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { useBrowserAgentNames } from './useBrowserAgentNames';
export type { BrowserAskTarget, BrowserAnswerTab } from './browserAnswerModel';
export type { BrowserAnswerPalaceViewState } from './useBrowserAnswerPalace';
export type { BrowserAnswerPrimeViewState } from './useBrowserAnswerPrime';
export type BrowserAnswerState = BrowserAnswerTab & {
  readonly tabs: readonly BrowserAnswerTab[];
  readonly activeAnswerId: string | null;
  readonly onSelectAnswer: (answerId: string) => void;
  readonly onCloseAnswer: (answerId: string) => void;
  readonly onRetry: () => void;
  readonly retryLabel: string;
  readonly onBackToPage: () => void;
  readonly palace: BrowserAnswerPalaceViewState;
  readonly onSaveToPalace: () => void;
  readonly onRetryPalace: () => void;
  readonly prime: BrowserAnswerPrimeViewState;
  readonly onSendToPrime: () => void;
  readonly onRetryPrime: () => void;
  readonly onOpenPrime: () => void;
};
export function useBrowserAnswerBridge({ activeId, conversations, loadConversation, send, browser, sendPreparedAnswer, openConversation, onPrimeObserved }: {
  readonly activeId: string | null;
  readonly conversations: readonly BrowserAnswerConversation[];
  readonly loadConversation: (conversationId: string) => Promise<void>;
  readonly send: (prompt: string, observedURL: string, conversationId?: string) => string | null;
  readonly browser: BrowserControlApi;
  readonly sendPreparedAnswer?: (preparation: BrowserAnswerPrimePreparation) => Promise<Accepted>;
  readonly openConversation?: (conversationId: string) => void | Promise<void>;
  readonly onPrimeObserved?: (state: BrowserAnswerPrimeState) => void | Promise<void>;
}) {
  const [requests, setRequests] = useState<readonly BrowserAnswerRequest[]>([]);
  const [activeAnswerId, setActiveAnswerId] = useState<string | null>(null);
  const [closed, setClosed] = useState<ReadonlySet<string>>(new Set());
  const pendingClose = useRef(new Set<string>());
  const closedRef = useRef<ReadonlySet<string>>(closed);
  closedRef.current = new Set([...closed, ...pendingClose.current]);
  const activeAnswerRef = useRef<string | null>(activeAnswerId);
  activeAnswerRef.current = activeAnswerId;
  const attempted = useRef(new Set<string>());
  const recording = useRef(new Map<string, Promise<boolean>>());
  const [recordErrors, setRecordErrors] = useState<ReadonlyMap<string, string>>(new Map());
  const [recordRevision, setRecordRevision] = useState(0);
  const [loadErrors, setLoadErrors] = useState<ReadonlyMap<string, string>>(new Map());
  const [closeErrors, setCloseErrors] = useState<ReadonlyMap<string, string>>(new Map());
  const loadingAnswers = useRef(new Map<string, Promise<void>>());
  const browserStateRef = useRef(browser.state);
  browserStateRef.current = browser.state;
  const agentLabel = useBrowserAgentNames(conversations.map((item) => item.standingAgentId));
  const nameOf = (conversation: BrowserAnswerConversation | undefined): string => conversation === undefined ? ''
    : agentLabel(conversation.standingAgentId) || conversation.agentName || conversation.title || conversation.standingAgentId;
  // observedURL is the page the question is about; '' asks without a page. The answer is recorded against the tab it
  // was asked from either way, so Back returns there.
  const onAsk = useCallback((prompt: string, observedURL: string, explicitConversationId?: string): string | null => {
    const conversationId = explicitConversationId ?? activeId;
    const { active_tab_id: tabId, target_id: targetId, generation } = browser.state;
    const source = browser.state.tabs.find((tab) => tab.id === tabId);
    const privateAccessOff = source?.private === true && !source.agent_readable;
    const askedFrom = privateAccessOff ? '' : observedURL || (browser.state.url ?? '');
    const refusal = conversationId === null || !conversations.some((item) => item.conversationId === conversationId && item.hydrated) ? 'conversation_not_loaded'
      : privateAccessOff && observedURL !== '' ? 'private_agent_access_off'
        : tabId === '' || (!privateAccessOff && askedFrom === '') ? 'no_tab' : prompt.trim() === '' ? 'empty_question' : targetId === null || generation === null ? 'browser_not_attached' : '';
    reportActiveUIEvent({ level: refusal === '' ? 'debug' : 'info', event: 'browser.ask.decided', surface: 'browser', cause: refusal || undefined,
      conversation_id: conversationId ?? undefined, fields: { sent: refusal === '', about_page: observedURL !== '', tab_id: tabId } });
    if (refusal !== '' || conversationId === null || targetId === null || generation === null) return null;
    // Private page asks use the gated browser tool. No private URL enters the
    // message or a retained Browser answer even if its toggle is stale here.
    if (source?.private) {
      const question = observedURL === '' ? prompt : `${prompt}\n\nUse the active private browser tab as the source.`;
      return send(question, '', conversationId);
    }
    const requestId = send(prompt, observedURL, conversationId);
    if (requestId === null) return null;
    const answerId = crypto.randomUUID();
    setRequests((previous) => [...previous, { answerId, requestId, conversationId, tabId, observedURL: askedFrom, prompt: prompt.trim(),
      createdAt: new Date().toISOString(), targetId, generation }]);
    activeAnswerRef.current = answerId; setActiveAnswerId(answerId);
    return requestId;
  }, [activeId, browser.state, conversations, send]);
  const tabs = useMemo<BrowserAnswerTab[]>(() => {
    const persisted = browser.state.answers.filter((item) => !closed.has(item.id)).map((item) => {
      const conversation = conversations.find((candidate) => candidate.conversationId === item.conversation_id);
      const operation = conversation?.operations.find((candidate) => candidate.operationId === item.operation_id);
      const local = requests.find((candidate) => candidate.answerId === item.id);
      const content = answerContent(conversation, item.operation_id);
      return { answerId: item.id, tabId: item.tab_id, requestId: item.request_id, conversationId: item.conversation_id,
        operationId: item.operation_id, observedURL: item.observed_url, state: operation?.state ?? (conversation?.hydrated ? item.state : 'unavailable'),
        ...content, detail: loadErrors.get(item.id) || recordErrors.get(item.id) || closeErrors.get(item.id) || content.detail,
        prompt: content.prompt || local?.prompt || '', createdAt: item.created_at,
        authorLabel: nameOf(conversation) };
    });
    for (const request of requests) {
      if (closed.has(request.answerId) || persisted.some((item) => item.answerId === request.answerId)) continue;
      const conversation = conversations.find((candidate) => candidate.conversationId === request.conversationId);
      const operation = conversation?.operations.find((candidate) => candidate.requestId === request.requestId);
      const content = answerContent(conversation, operation?.operationId ?? '');
      persisted.push({ answerId: request.answerId, tabId: request.tabId, requestId: request.requestId, conversationId: request.conversationId,
        operationId: operation?.operationId ?? '', observedURL: request.observedURL, state: operation?.state ?? 'queued',
        ...content, detail: loadErrors.get(request.answerId) || recordErrors.get(request.answerId) || closeErrors.get(request.answerId) || content.detail,
        prompt: request.prompt, createdAt: content.createdAt || request.createdAt, authorLabel: nameOf(conversation) });
    }
    return persisted;
  }, [agentLabel, browser.state.answers, closeErrors, closed, conversations, loadErrors, recordErrors, requests]);
  const recordReference = useCallback((tab: BrowserAnswerTab): Promise<boolean> => {
    const existing = recording.current.get(tab.answerId);
    if (existing) return existing;
    const pending = browser.control('record_answer_ref', undefined, { answer_id: tab.answerId, tab_id: tab.tabId,
      conversation_id: tab.conversationId, request_id: tab.requestId, operation_id: tab.operationId,
      observed_url: tab.observedURL, answer_state: tab.state }).then((reply) => {
      if (reply.outcome === 'accepted') {
        setRecordErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
        return true;
      }
      setRecordErrors((previous) => new Map(previous).set(tab.answerId, 'Answer could not be saved. Retry saving answer.'));
      return false;
    }).catch(() => {
      setRecordErrors((previous) => new Map(previous).set(tab.answerId, 'Answer could not be saved. Retry saving answer.'));
      return false;
    });
    recording.current.set(tab.answerId, pending);
    const settled = (): void => { recording.current.delete(tab.answerId); setRecordRevision((value) => value + 1); };
    pending.then(settled, settled);
    return pending;
  }, [browser]);
  const { palaceFor, saveSelected } = useBrowserAnswerPalace({ activeAnswerId, tabs, browser, ensureReference: recordReference });
  const { primeFor, sendSelected: sendToPrime, retrySelected: retryPrime, openSelected: openPrime } = useBrowserAnswerPrime({
    activeAnswerId, tabs, browser, ensureReference: recordReference, sendPreparedAnswer, openConversation, onPrimeObserved,
  });

  useEffect(() => {
    for (const request of requests) {
      if (closedRef.current.has(request.answerId)) continue;
      const conversation = conversations.find((item) => item.conversationId === request.conversationId);
      const operation = conversation?.operations.find((item) => item.requestId === request.requestId);
      if (!operation?.operationId || browser.state.target_id !== request.targetId || browser.state.generation !== request.generation) continue;
      const key = `${request.answerId}:${operation.operationId}:${operation.state}`;
      const tab = tabs.find((candidate) => candidate.answerId === request.answerId);
      if (!tab || recording.current.has(request.answerId) || attempted.current.has(key)) continue;
      attempted.current.add(key);
      void recordReference({ ...tab, operationId: operation.operationId, state: operation.state });
    }
  }, [browser.state.generation, browser.state.target_id, conversations, recordReference, recordRevision, requests, tabs]);

  const loadAnswer = useCallback((tab: BrowserAnswerTab): Promise<void> => {
    const existing = loadingAnswers.current.get(tab.answerId);
    if (existing) return existing;
    const known = conversations.some((item) => item.conversationId === tab.conversationId && item.hydrated);
    if (known) {
      setLoadErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
      return Promise.resolve();
    }
    setLoadErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
    const pending = loadConversation(tab.conversationId).catch((cause: unknown) => {
      const message = cause instanceof Error ? cause.message : 'The saved answer could not be loaded.';
      setLoadErrors((previous) => new Map(previous).set(tab.answerId, message));
      throw cause;
    });
    loadingAnswers.current.set(tab.answerId, pending);
    const settled = (): void => { loadingAnswers.current.delete(tab.answerId); };
    pending.then(settled, settled);
    return pending;
  }, [conversations, loadConversation]);

  const onSelectAnswer = useCallback((answerId: string) => {
    if (closedRef.current.has(answerId)) return;
    setActiveAnswerId(answerId || null);
    activeAnswerRef.current = answerId || null;
    const tab = tabs.find((item) => item.answerId === answerId);
    if (tab) void loadAnswer(tab).catch(() => undefined);
  }, [loadAnswer, tabs]);

  const returnToPage = useCallback(async (tab: BrowserAnswerTab): Promise<boolean> => {
    const state = browserStateRef.current;
    const source = state.tabs.find((item) => item.id === tab.tabId && item.url === tab.observedURL);
    if (source?.id === state.active_tab_id) return true;
    // Preserve a source tab that has since moved elsewhere. Restore its observed
    // page in a new tab rather than overwriting the user's later navigation.
    const reply = source ? await browser.control('switch_tab', undefined, { tab_id: source.id })
      : await browser.control('new_tab', tab.observedURL);
    return reply.outcome === 'accepted' || reply.outcome === 'observed';
  }, [browser]);
  const onBackToPage = useCallback(() => {
    const tab = tabs.find((item) => item.answerId === activeAnswerRef.current);
    if (!tab) return;
    void returnToPage(tab).then((returned) => {
      if (returned && activeAnswerRef.current === tab.answerId) {
        activeAnswerRef.current = null; setActiveAnswerId(null);
      }
    }).catch(() => undefined);
  }, [returnToPage, tabs]);

  const onCloseAnswer = useCallback((answerId: string) => {
    const tab = tabs.find((item) => item.answerId === answerId);
    if (!tab || closedRef.current.has(answerId)) return;
    pendingClose.current.add(answerId);
    closedRef.current = new Set(closedRef.current).add(answerId);
    void (async () => {
      // Close is always sent. The host tombstone prevents a late record from resurrecting this ID.
      const reply = await browser.control('close_answer_ref', undefined, { answer_id: answerId });
      if (reply.outcome !== 'accepted') throw new Error('Answer close rejected');
      pendingClose.current.delete(answerId);
      setCloseErrors((previous) => { const next = new Map(previous); next.delete(answerId); return next; });
      setClosed((previous) => new Set(previous).add(answerId));
      if (activeAnswerRef.current === answerId) {
        activeAnswerRef.current = null; setActiveAnswerId(null);
        await returnToPage(tab).catch(() => undefined);
      }
    })().catch(() => {
      pendingClose.current.delete(answerId);
      const next = new Set(closedRef.current); next.delete(answerId); closedRef.current = next;
      setCloseErrors((previous) => new Map(previous).set(answerId, 'The answer tab could not be closed. Try closing it again.'));
    });
  }, [browser, returnToPage, tabs]);

  const onRetry = useCallback(() => {
    const tab = tabs.find((item) => item.answerId === activeAnswerRef.current);
    if (!tab || closedRef.current.has(tab.answerId) || tab.operationId === '') return;
    const local = requests.find((request) => request.answerId === tab.answerId);
    if (local && (browserStateRef.current.target_id !== local.targetId || browserStateRef.current.generation !== local.generation)) return;
    attempted.current.add(`${tab.answerId}:${tab.operationId}:${tab.state}`);
    setRecordErrors((previous) => { const next = new Map(previous); next.delete(tab.answerId); return next; });
    void recordReference(tab);
  }, [recordReference, requests, tabs]);

  const answer = useMemo(() => {
    const selected = tabs.find((item) => item.answerId === activeAnswerId) ?? tabs[tabs.length - 1];
    if (!selected) return null;
    const local = requests.find((request) => request.answerId === selected.answerId);
    const retryable = recordErrors.has(selected.answerId) && selected.operationId !== ''
      && (!local || (browserStateRef.current.target_id === local.targetId && browserStateRef.current.generation === local.generation));
    const palace = palaceFor(selected.answerId);
    const prime = primeFor(selected.answerId);
    return { ...selected, tabs, activeAnswerId, onSelectAnswer, onCloseAnswer, onRetry,
      retryLabel: retryable ? 'Retry saving answer' : '', onBackToPage, palace, onSaveToPalace: saveSelected, onRetryPalace: saveSelected,
      prime, onSendToPrime: sendToPrime, onRetryPrime: retryPrime, onOpenPrime: openPrime };
  }, [activeAnswerId, onBackToPage, onCloseAnswer, onRetry, onSelectAnswer, openPrime, palaceFor, primeFor, recordErrors, requests, retryPrime, saveSelected, sendToPrime, tabs]);
  // A target is named by its agent; two open conversations with one agent also carry their titles, so each stays addressable.
  const hydrated = conversations.filter((item) => item.hydrated);
  const askTargets = hydrated.map((item) => {
    const name = nameOf(item);
    const shared = item.title !== '' && item.title !== name && hydrated.some((other) => other !== item && other.standingAgentId === item.standingAgentId);
    return { conversationId: item.conversationId, agentId: item.standingAgentId, label: shared ? `${name} (${item.title})` : name };
  });
  return { onAsk, answer, askTargets, askTargetId: activeId };
}

export default useBrowserAnswerBridge;
