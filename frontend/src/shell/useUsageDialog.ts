import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import { bridgeFailureText } from '../bridge/bridgeFailureText';
import { transportDropCause } from '../bridge/transportDropCause';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { createPersistentFailureProbe } from '../diagnostic/persistentFailure';
import type { HostClient } from '../bridge/client';
import type { UseShellStateResult } from './useShellState';
import type { UsageSummaryClient } from '../usage/usageClient';
import type { SubscriptionComparisonClient } from '../usage/subscriptionClient';
import type { BillingReportPageClient } from '../usage/billingReportClient';
import type { UsageHistoryClient } from '../usage/usageHistoryClient';
import type { UsageSummaryView, UsageSummaryQuery } from '../usage/usageClient';
import type { UsageDiagnosticModalProps } from '../usage/UsageDiagnosticModal';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { RequestPolicyClient } from '../bridge/configClient';
import { contextWindowNotice } from '../usage/contextMeasurementText';
import { contextPercentEstimated } from '../usage/contextProvenance';
import { contextMatchesCurrentSelection, contextRequestMatchesSelection } from '../usage/contextScope';
import { hasOllamaEstimate, OLLAMA_RATE_PROVENANCE } from '../usage/usageOllamaProvenance';
import { useContextCompactionSettings } from './useContextCompactionSettings';
import { contextStripTooltipText, laneStripTooltipText, todayStripTooltipText, usageDetailTooltipText } from './usageStripTooltipText';
import { currentBillingLaneLabel, selectedRouteLane, type SelectedBindingLaneHint } from './usageLanePresentation';
import { selectedLane, todayCost as todayCostText, todayCostGap, todayCounts, todayFallback } from './usageStripValues';
import { contextFigureKey, contextFigureToShow, type ContextFigureMemory } from './usageStripContext';
import { sameUsageSummaryProjection } from './usageSummaryProjection';
export type { SelectedBindingLaneHint } from './usageLanePresentation';
import { selectedOllamaPlanCreditDetail } from './usagePlanCredit';

function todayQuery(conversationId?: string, routeModel?: RouteModelChoice): UsageSummaryQuery {
  return {
    calendar_date: 'today', calendar_timezone: 'local',
    context_conversation_id: conversationId, selected_route_model: routeModel,
    filter: {}, limit: 25,
  };
}
export interface UsageDialogOptions {
  readonly shell: UseShellStateResult;
  readonly client?: UsageSummaryClient & SubscriptionComparisonClient & BillingReportPageClient & UsageHistoryClient;
  readonly policyClient?: Pick<RequestPolicyClient, 'readConfig'> & Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;
  readonly selectedRouteModel?: RouteModelChoice;
  readonly topology?: ProviderTopologyObservation;
  /** Synchronous fallback for the lane pill before a live reply confirms it. */
  readonly selectedBindingLane?: SelectedBindingLaneHint;
  readonly conversationId?: string;
  readonly emptyConversationHydrated?: boolean;
  /** Opt in only when the operator explicitly selects a conversation detail scope. */
  readonly detailConversationFilter?: boolean;
  readonly operationsRevision?: string | number;
  readonly activeOperations?: number | null;
}

export interface UsageStripAmbientProps {
  readonly contextTokens?: string | number;
  readonly contextPercent?: string | number;
  /** The word the face shows when there is no reading at all; never empty. */
  readonly contextFallback?: string;
  readonly contextTooltip?: string;
  readonly contextPending?: boolean;
  readonly contextStale?: boolean;
  /** True when the numerator or the request window used by the percentage is estimated. */
  readonly contextEstimated?: boolean;
  /** The host confirmed this conversation has no provider request yet. */
  readonly contextNoRequest?: boolean;
  /** Where the meter's window came from (host window_source), for the face label. */
  readonly contextWindowSource?: string;
  /** One-time notice per cause: Gormlin's default window is in use, or compaction is off. */
  readonly windowNotice?: string;
  readonly onWindowNoticeDismiss?: () => void;
  readonly todayInput?: string | number;
  readonly todayOutput?: string | number;
  readonly todayCost?: string | number;
  /** Why the spend is more than the known amount, in words; '' when it is not. */
  readonly todayCostGap?: string;
  /** The word the Today block shows before any totals exist (reading, not ready, unavailable). */
  readonly todayFallback?: string;
  readonly coverageLabel?: string;
  readonly todayInputPartial?: boolean;
  readonly todayOutputPartial?: boolean;
  readonly todayTooltip?: string;
  readonly lane?: string;
  readonly laneTooltip?: string;
  readonly detailTooltip?: string;
  readonly cacheSpike?: string;
  readonly stale?: boolean;
  readonly error?: string;
  /** False while the host connection is not ready. */
  readonly ready?: boolean;
}

function normalizeOptions(value: UsageDialogOptions | UseShellStateResult): UsageDialogOptions {
  return 'shell' in value ? value : { shell: value };
}
const attemptsOfKind = (valuation: UsageSummaryView['window_valuation'], kind: string): number | undefined =>
  valuation?.models.filter((model) => model.kind === kind).reduce((sum, model) => sum + model.attempt_count, 0);

function causeMessage(cause: unknown): string {
  if (typeof cause === 'object' && cause !== null && 'message' in cause) return String((cause as { message: unknown }).message);
  return bridgeFailureText(cause);
}
/** Owns the live Today query and the modal's independently selected scope. */
export function useUsageDialog(value: UsageDialogOptions | UseShellStateResult) {
  const options = normalizeOptions(value);
  const { shell, client, policyClient, selectedRouteModel, selectedBindingLane, topology, conversationId, emptyConversationHydrated, detailConversationFilter = false, operationsRevision, activeOperations } = options;
  const compaction = useContextCompactionSettings(policyClient);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [notReadyPulse, setNotReadyPulse] = useState(0);
  useEffect(() => {
    if (notReadyPulse === 0) return undefined;
    const timer = window.setTimeout(() => setNotReadyPulse(0), 3000);
    return () => window.clearTimeout(timer);
  }, [notReadyPulse]);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  const detailFilter = useMemo(() => detailConversationFilter && conversationId ? { conversation_id: conversationId } : {}, [conversationId, detailConversationFilter]);
  const [query, setQuery] = useState<UsageSummaryQuery>(() => ({ ...todayQuery(conversationId, selectedRouteModel), filter: detailFilter }));
  const [ambientTodayReply, setAmbientTodayReply] = useState<UsageSummaryView | null>(null);
  const [ambientTodayError, setAmbientTodayError] = useState<string | null>(null);
  const [ambientTodayStale, setAmbientTodayStale] = useState(false);
  const [ambientTodayLoading, setAmbientTodayLoading] = useState(false);
  const ambientErrorRef = useRef(ambientTodayError); ambientErrorRef.current = ambientTodayError;
  const ambientStaleRef = useRef(ambientTodayStale); ambientStaleRef.current = ambientTodayStale;
  const ambientLoadingRef = useRef(ambientTodayLoading); ambientLoadingRef.current = ambientTodayLoading;
  const updateAmbientError = useCallback((next: string | null) => { if (ambientErrorRef.current !== next) { ambientErrorRef.current = next; setAmbientTodayError(next); } }, []);
  const updateAmbientStale = useCallback((next: boolean) => { if (ambientStaleRef.current !== next) { ambientStaleRef.current = next; setAmbientTodayStale(next); } }, []);
  const updateAmbientLoading = useCallback((next: boolean) => { if (ambientLoadingRef.current !== next) { ambientLoadingRef.current = next; setAmbientTodayLoading(next); } }, []);
  const [usageRefreshKey, setUsageRefreshKey] = useState(0);
  const [dismissedWindowNotices, setDismissedWindowNotices] = useState<ReadonlySet<string>>(() => new Set());
  const contextFigures = useRef<ContextFigureMemory>(new Map());
  const generation = useRef(0);
  const inFlight = useRef(false);
  const rerun = useRef(false);
  const ambientReplyRef = useRef<UsageSummaryView | null>(null);
  ambientReplyRef.current = ambientTodayReply;
  const { setUsageModalOpen } = shell;
  const modalOpen = shell.usageModalOpen;
  const ambientQuery = useMemo(() => todayQuery(conversationId, selectedRouteModel), [conversationId, selectedRouteModel]);
  const requestRef = useRef({ client, query: ambientQuery });
  requestRef.current = { client, query: ambientQuery };
  // The strip's read: log persistent failures only; reconnect already records transport drops.
  const ambientFailure = useMemo(() => createPersistentFailureProbe({ event: 'usage.today.read.failed', surface: 'chat',
    report: reportActiveUIEvent, fields: { effect: 'last figures kept', recovery: 'next usage or global_work push' } }), []);

  const refreshAmbient = useCallback(async () => {
    const current = requestRef.current;
    if (current.client === undefined) return;
    if (inFlight.current) { rerun.current = true; return; }
    inFlight.current = true;
    const requestGeneration = generation.current + 1; generation.current = requestGeneration;
    if (ambientReplyRef.current === null) updateAmbientLoading(true);
    updateAmbientError(null);
    try {
      const next = await current.client.usageSummary(current.query);
      if (generation.current !== requestGeneration) return;
      if (next.error) throw new Error(next.error.message);
      if (!sameUsageSummaryProjection(ambientReplyRef.current, next, modalOpen)) setAmbientTodayReply(next);
      else reportActiveUIEvent({ level: 'debug', event: 'usage.today.reply_unchanged', surface: 'chat', conversation_id: current.query.context_conversation_id, cause: 'same_usage_projection' });
      updateAmbientStale(false); ambientFailure.ok();
    } catch (cause: unknown) {
      if (generation.current !== requestGeneration) return;
      updateAmbientStale(ambientReplyRef.current !== null);
      updateAmbientError(causeMessage(cause));
      // The strip keeps its last figures and draws nothing for the failure; the next usage push reads again.
      // A dropped socket is recorded once by the reconnect (bridge.transport.closed) and this read
      // repeats there; anything else is this read's, once the same cause persists.
      if (transportDropCause(cause) === null) ambientFailure.fail(causeMessage(cause));
    } finally {
      inFlight.current = false;
      if (generation.current === requestGeneration) updateAmbientLoading(false);
      if (rerun.current) { rerun.current = false; void refreshAmbient(); }
    }
  }, [modalOpen, updateAmbientError, updateAmbientLoading, updateAmbientStale]);

  useEffect(() => {
    if (client === undefined || policyClient === undefined) return;
  // Read the summary once and whenever usage/work moves.
    let disposed = false;
    const stop = subscribePushedRead(policyClient, ['usage', 'global_work'], async () => {
      if (!disposed) { if (modalOpen) setUsageRefreshKey((key) => key + 1); await refreshAmbient(); }
    }, { minGapMs: 1000 });
    return () => { disposed = true; generation.current += 1; stop(); };
  }, [client, policyClient, conversationId, modalOpen, refreshAmbient, selectedRouteModel]);

  const open = useCallback(() => {
  // Keyboard shortcuts can reach this while the strip button is disabled; show a failed-open notice.
    if (client === undefined) { setNotReadyPulse((count) => count + 1); return; }
  // Return focus to the invoker in Chat, Admin or a keyboard shortcut.
    returnFocusRef.current = typeof document !== 'undefined' && document.activeElement instanceof HTMLElement
      && document.activeElement !== document.body ? document.activeElement : triggerRef.current;
    setQuery({ ...todayQuery(conversationId, selectedRouteModel), filter: detailFilter });
    setUsageModalOpen(true);
    void refreshAmbient();
  }, [client, conversationId, detailFilter, refreshAmbient, selectedRouteModel, setUsageModalOpen]);
  const close = useCallback(() => setUsageModalOpen(false), [setUsageModalOpen]);
  // usage-02-lane-pill-blank: before any live reply lands for this binding
  // (no cache entry yet either), fall back to the synchronous topology-wire
  // hint so the pill shows the binding's actual configured lane immediately
  // rather than rendering blank until the first usage.summary reply arrives.
  const lane = selectedLane(topology, selectedRouteModel,
    selectedRouteModel ? selectedRouteLane(topology, selectedRouteModel) : selectedBindingLane);
  const laneInfo = lane.hint?.intendedClass ? {
    intendedClass: lane.hint.intendedClass,
    accountLabel: lane.hint.accountLabel,
    billingLaneLabel: lane.hint.billingLaneLabel,
  } : undefined;
  const measured = ambientTodayReply?.context_window;
  const contextIdentityMatches = contextMatchesCurrentSelection(
    ambientTodayReply, conversationId, selectedRouteModel);
  const contextMatches = !ambientTodayStale && contextIdentityMatches;
  const contextInput = contextIdentityMatches ? measured?.input_tokens : null;
  const contextLimit = contextIdentityMatches ? measured?.usable_tokens : null;
  const requestMatches = contextRequestMatchesSelection(ambientTodayReply, conversationId, selectedRouteModel);
  // "No request yet" only when the host had no estimate to offer either (the estimate keeps the reason).
  const noRequest = !ambientTodayStale && measured?.reason === 'no_request_observed' && measured.status === 'unavailable' && requestMatches;
  const startupZero = noRequest && emptyConversationHydrated === true;
  // The meter never shows a bare dash: with no reading it says why in a word, and the tooltip says more.
  const contextFallback = client === undefined ? 'host not ready' : !conversationId ? 'no chat'
    : !ambientTodayReply ? ambientTodayError ? 'unavailable' : 'reading'
    : noRequest ? 'no request yet' : requestMatches ? 'unavailable' : 'reading';
  // Once per conversation+model+cause per session: the host is compacting at
  // Gormlin's default window (and why), or automatic compaction is off.
  const notice = contextMatches && measured ? contextWindowNotice(measured) : undefined;
  const noticeKey = notice ? `${conversationId ?? ''}\u0000${measured?.model_id ?? ''}\u0000${notice.key}` : undefined;
  const windowNotice = notice && noticeKey !== undefined && !dismissedWindowNotices.has(noticeKey) ? notice.text : undefined;
  const dismissWindowNotice = useCallback(() => {
    if (noticeKey !== undefined) setDismissedWindowNotices((current) => new Set(current).add(noticeKey));
  }, [noticeKey]);
  const compact = (count: number): string => count >= 1_000_000 ? `${(count / 1_000_000).toFixed(1)}M`
    : count >= 1_000 ? `${(count / 1_000).toFixed(1)}k` : String(count);
  const apiSpend = ambientTodayReply?.window_valuation?.estimated_api_cost;
  const baseTodayCost = todayCostText(client !== undefined, ambientTodayReply, ambientTodayError, topology);
  const todayCost = hasOllamaEstimate(ambientTodayReply?.window_valuation)
    ? `${baseTodayCost}; ${OLLAMA_RATE_PROVENANCE}` : baseTodayCost;
  const costGap = todayCostGap(ambientTodayReply);
  const counts = todayCounts(ambientTodayReply);
  const todayTooltip = todayStripTooltipText({
    input: counts.input,
    output: counts.output,
    inputMissingAttempts: ambientTodayReply?.totals.token_coverage?.input_gap_attempts,
    outputMissingAttempts: ambientTodayReply?.totals.token_coverage?.output_gap_attempts,
    cost: todayCost,
    meteredAttempts: apiSpend?.attempt_count,
    valuedAttempts: apiSpend?.valued_attempts,
    partialAttempts: apiSpend?.partial_attempts,
    costGap,
    // Counted from the host's per-model rows: its totals are left out when there are none, or mixed currencies.
    apiAttempts: attemptsOfKind(ambientTodayReply?.window_valuation, 'estimated_api_cost'),
    subscriptionAttempts: attemptsOfKind(ambientTodayReply?.window_valuation, 'api_equivalent'),
    totalAttempts: ambientTodayReply?.totals.attempts,
    stale: ambientTodayStale,
    asOf: ambientTodayReply?.as_of,
  });
  const contextTooltip = contextStripTooltipText({
    measurement: contextIdentityMatches ? measured : undefined,
    settings: compaction.settings,
    settingsAvailable: compaction.available,
    noRequest,
    startupZero,
    selectionMismatch: !contextIdentityMatches && (measured?.status === 'observed' || measured?.status === 'estimated'),
    unavailableReason: requestMatches && measured?.status !== 'observed' && measured?.status !== 'estimated' ? measured?.reason : undefined,
    fallback: contextFallback,
    stale: ambientTodayStale && contextIdentityMatches,
    pending: contextIdentityMatches && measured?.newer_attempt_id !== undefined,
    asOf: measured?.observed_at ?? ambientTodayReply?.as_of,
  });
  const planCreditDetail = selectedOllamaPlanCreditDetail({ selectedRouteModel, topology,
    reply: ambientTodayReply, stale: ambientTodayStale });
  // The face shows only the used count; the limit stays in the tooltip. While a turn runs or a
  // read fails there is no current reading: the last figure for this chat and model stays shown.
  const contextFigure = contextFigureToShow(contextFigures.current, contextFigureKey(conversationId, selectedRouteModel), {
    tokens: contextInput !== null && contextInput !== undefined ? compact(contextInput) : startupZero ? 0 : undefined,
    percent: contextInput !== null && contextInput !== undefined && contextLimit !== null && contextLimit !== undefined && contextLimit > 0
      ? Number((contextInput / contextLimit * 100).toFixed(1)) : undefined,
    estimated: contextIdentityMatches && contextPercentEstimated(measured),
    windowSource: contextIdentityMatches ? measured?.window_source : undefined,
    tooltip: contextTooltip,
  });
  const stripProps: UsageStripAmbientProps = {
    contextTokens: contextFigure?.tokens,
    contextPercent: contextFigure?.percent,
    contextEstimated: contextFigure?.estimated,
    contextWindowSource: contextFigure?.windowSource,
    contextTooltip: contextFigure?.tooltip,
    windowNotice, onWindowNoticeDismiss: dismissWindowNotice,
    todayInput: counts.input,
    todayOutput: counts.output,
    todayFallback: todayFallback(client !== undefined, ambientTodayReply, ambientTodayError),
    todayCost,
    todayCostGap: costGap,
    todayInputPartial: (ambientTodayReply?.totals.token_coverage?.input_gap_attempts ?? 0) > 0,
    todayOutputPartial: (ambientTodayReply?.totals.token_coverage?.output_gap_attempts ?? 0) > 0,
    todayTooltip,
    lane: laneInfo?.intendedClass,
    laneTooltip: [lane.reason ?? laneStripTooltipText(laneInfo?.intendedClass, laneInfo?.accountLabel, laneInfo?.billingLaneLabel), planCreditDetail].filter(Boolean).join(' · '),
    detailTooltip: usageDetailTooltipText(todayTooltip, client !== undefined),
    stale: ambientTodayStale,
    error: ambientTodayError ?? undefined,
    ready: client !== undefined,
  };
  const modalProps: UsageDiagnosticModalProps | null = client === undefined ? null : {
    client, open: modalOpen, onClose: close, returnFocusRef, query,
    ambientReply: ambientTodayReply, ambientError: ambientTodayError, ambientStale: ambientTodayStale,
    ambientLoading: ambientTodayLoading, refreshAmbient, usageRefreshKey,
  };
  return { triggerRef, query, open, close, ambientTodayReply, ambientTodayError, ambientTodayStale, ambientTodayLoading, refreshAmbient, stripProps, modalProps, notReadyNotice: notReadyPulse > 0 };
}
