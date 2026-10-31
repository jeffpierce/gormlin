import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { UseShellStateResult } from './useShellState';
import type { UsageSummaryClient } from '../usage/usageRequests';
import type { SubscriptionComparisonClient } from '../usage/subscriptionComparisonWire';
import type { BillingReportPageClient } from '../usage/billingWire';
import type { UsageHistoryClient } from '../usage/usageHistoryWire';
import type { UsageSummaryReply, UsageSummaryRequest } from '../usage/usageWire';
import type { UsageDiagnosticModalProps } from '../usage/UsageDiagnosticModal';
import type { RouteModelChoice } from '../bridge/routeModelChoiceWire';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { RequestPolicyClient } from '../bridge/requestPolicyWire';
import { contextWindowNotice } from '../usage/contextMeasurementText';
import { contextMatchesCurrentSelection, contextRequestMatchesSelection } from '../usage/contextScope';
import { hasOllamaEstimate, OLLAMA_RATE_PROVENANCE } from '../usage/usageOllamaProvenance';
import { useContextCompactionSettings } from './useContextCompactionSettings';
import { contextStripTooltipText, laneStripTooltipText, todayStripTooltipText, usageDetailTooltipText } from './usageStripTooltipText';
import { currentBillingLaneLabel, selectedRouteLane, type SelectedBindingLaneHint } from './usageLanePresentation';

export type { SelectedBindingLaneHint } from './usageLanePresentation';
import { selectedOllamaPlanCreditDetail } from './usagePlanCredit';

function todayQuery(selectedBindingId?: string, conversationId?: string, routeModel?: RouteModelChoice): UsageSummaryRequest {
  return {
    calendar_date: 'today', calendar_timezone: 'local', selected_binding_id: routeModel ? undefined : selectedBindingId,
    context_conversation_id: conversationId, selected_route_model: routeModel,
    filter: {}, limit: 25,
  };
}

export interface UsageDialogOptions {
  readonly shell: UseShellStateResult;
  readonly client?: UsageSummaryClient & SubscriptionComparisonClient & BillingReportPageClient & UsageHistoryClient;
  readonly policyClient?: Pick<RequestPolicyClient, 'readConfig'>;
  readonly selectedBindingId?: string;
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
  readonly contextTooltip?: string;
  readonly contextPending?: boolean;
  readonly contextStale?: boolean;
  /** True when the meter is an estimate from the last request on a different model. */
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

function causeMessage(cause: unknown): string {
  if (typeof cause === 'object' && cause !== null && 'message' in cause) return String((cause as { message: unknown }).message);
  return String(cause);
}

/** Owns the live Today query and the modal's independently selected scope. */
export function useUsageDialog(value: UsageDialogOptions | UseShellStateResult) {
  const options = normalizeOptions(value);
  const { shell, client, policyClient, selectedBindingId, selectedRouteModel, selectedBindingLane, topology, conversationId, emptyConversationHydrated, detailConversationFilter = false, operationsRevision, activeOperations } = options;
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
  const [query, setQuery] = useState<UsageSummaryRequest>(() => ({ ...todayQuery(selectedBindingId, conversationId, selectedRouteModel), filter: detailFilter }));
  const [ambientTodayReply, setAmbientTodayReply] = useState<UsageSummaryReply | null>(null);
  const [ambientTodayError, setAmbientTodayError] = useState<string | null>(null);
  const [ambientTodayStale, setAmbientTodayStale] = useState(false);
  const [ambientTodayLoading, setAmbientTodayLoading] = useState(false);
  const [dismissedWindowNotices, setDismissedWindowNotices] = useState<ReadonlySet<string>>(() => new Set());
  const generation = useRef(0);
  const inFlight = useRef(false);
  const rerun = useRef(false);
  const ambientReplyRef = useRef<UsageSummaryReply | null>(null);
  ambientReplyRef.current = ambientTodayReply;
  const { setUsageModalOpen } = shell;
  const modalOpen = shell.usageModalOpen;
  const ambientQuery = useMemo(() => todayQuery(selectedBindingId, conversationId, selectedRouteModel), [selectedBindingId, conversationId, selectedRouteModel]);
  const requestRef = useRef({ client, query: ambientQuery });
  requestRef.current = { client, query: ambientQuery };

  const refreshAmbient = useCallback(async () => {
    const current = requestRef.current;
    if (current.client === undefined) return;
    if (inFlight.current) { rerun.current = true; return; }
    inFlight.current = true;
    const requestGeneration = generation.current + 1; generation.current = requestGeneration;
    setAmbientTodayLoading(true); setAmbientTodayError(null);
    try {
      const next = await current.client.usageSummary(current.query);
      if (generation.current !== requestGeneration) return;
      if (next.error) throw new Error(next.error.message);
      setAmbientTodayReply(next); setAmbientTodayStale(false);
    } catch (cause: unknown) {
      if (generation.current !== requestGeneration) return;
      setAmbientTodayStale(ambientReplyRef.current !== null);
      setAmbientTodayError(causeMessage(cause));
    } finally {
      inFlight.current = false;
      if (generation.current === requestGeneration) setAmbientTodayLoading(false);
      if (rerun.current) { rerun.current = false; void refreshAmbient(); }
    }
  }, []);

  useEffect(() => {
    if (client === undefined) return;
    let disposed = false;
    let timer: number | undefined;
    const poll = async (): Promise<void> => {
      if (disposed) return;
      await refreshAmbient();
      if (disposed) return;
      const active = (activeOperations ?? ambientReplyRef.current?.live.active_operations ?? 0) > 0 || (ambientReplyRef.current?.live.active_sessions ?? 0) > 0;
      timer = window.setTimeout(() => { void poll(); }, active ? 5_000 : 30_000);
    };
    void poll();
    return () => { disposed = true; generation.current += 1; if (timer !== undefined) window.clearTimeout(timer); };
  }, [activeOperations, client, conversationId, operationsRevision, modalOpen, refreshAmbient, selectedBindingId, selectedRouteModel]);

  const open = useCallback(() => {
    // Keyboard shortcuts can reach this callback while the strip button is disabled.
    // The transcript shows the failed open attempt instead of crowding the strip.
    if (client === undefined) { setNotReadyPulse((count) => count + 1); return; }
    // Usage can open from Chat, Admin or a keyboard shortcut. Return to that invoker.
    returnFocusRef.current = typeof document !== 'undefined' && document.activeElement instanceof HTMLElement
      && document.activeElement !== document.body ? document.activeElement : triggerRef.current;
    setQuery({ ...todayQuery(selectedBindingId, conversationId, selectedRouteModel), filter: detailFilter });
    setUsageModalOpen(true);
    void refreshAmbient();
  }, [client, conversationId, detailFilter, refreshAmbient, selectedBindingId, selectedRouteModel, setUsageModalOpen]);
  const close = useCallback(() => setUsageModalOpen(false), [setUsageModalOpen]);
  // Only the lane pill is scoped to the exact selected binding: every other
  // reply field (totals, providers, agents, sessions) already covers the whole
  // current-host account regardless of which binding is selected for chat
  // (usage-presentation.v1.md: "all current host account usage remains the
  // ambient day total... Do not turn selected model changes into silent
  // day-total filtering"). Gating the whole reply on a binding match blanked
  // Today on every switch and left the pill blank until a fresh match landed.
  // Cache the last-observed lane per binding so a switch back to a binding
  // already seen this session shows its real, previously observed lane
  // immediately instead of blanking while the confirming request is in flight.
  const laneCache = useRef(new Map<string, {
    readonly intendedClass: string; readonly accountLabel?: string; readonly billingLaneLabel?: string;
  }>());
  const liveMetadata = ambientTodayReply?.live.selected_metadata ?? null;
  const liveBindingId = ambientTodayReply?.live.selected_binding?.model_binding_id;
  if (liveMetadata && liveBindingId) {
    laneCache.current.set(liveBindingId, {
      intendedClass: liveMetadata.intended_class,
      accountLabel: liveMetadata.account_label || undefined,
      billingLaneLabel: currentBillingLaneLabel(topology, liveMetadata.billing_lane_id),
    });
  }
  const laneCached = selectedRouteModel === undefined && selectedBindingId !== undefined ? laneCache.current.get(selectedBindingId) : undefined;
  // usage-02-lane-pill-blank: before any live reply lands for this binding
  // (no cache entry yet either), fall back to the synchronous topology-wire
  // hint so the pill shows the binding's actual configured lane immediately
  // rather than rendering blank until the first usage.summary reply arrives.
  const laneHint = selectedRouteModel ? selectedRouteLane(topology, selectedRouteModel) : selectedBindingLane;
  const laneHintUsable = laneHint?.intendedClass ? laneHint : undefined;
  const laneInfo = laneCached ?? (laneHintUsable?.intendedClass ? {
    intendedClass: laneHintUsable.intendedClass,
    accountLabel: laneHintUsable.accountLabel,
    billingLaneLabel: laneHintUsable.billingLaneLabel,
  } : undefined);
  const measured = ambientTodayReply?.context_window;
  const contextIdentityMatches = contextMatchesCurrentSelection(
    ambientTodayReply, conversationId, selectedBindingId, selectedRouteModel);
  const contextMatches = !ambientTodayStale && contextIdentityMatches;
  const contextInput = contextIdentityMatches ? measured?.input_tokens : null;
  const contextLimit = contextIdentityMatches ? measured?.usable_tokens : null;
  const noRequest = !ambientTodayStale && measured?.reason === 'no_request_observed'
    && contextRequestMatchesSelection(ambientTodayReply, conversationId, selectedBindingId, selectedRouteModel);
  const startupZero = noRequest && emptyConversationHydrated === true;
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
  const baseTodayCost = apiSpend?.attempt_count
    ? apiSpend.valued_attempts > 0
      ? `~${apiSpend.currency === 'USD' ? '$' : ''}${apiSpend.valued_subtotal} ${apiSpend.currency || 'currency unavailable'} API estimate${apiSpend.unpriced_attempts > 0 ? `; ${apiSpend.unpriced_attempts} unpriced` : ''}`
      : 'API estimate unavailable'
    : undefined;
  const todayCost = baseTodayCost && hasOllamaEstimate(ambientTodayReply?.window_valuation)
    ? `${baseTodayCost}; ${OLLAMA_RATE_PROVENANCE}` : baseTodayCost;
  const todayTooltip = todayStripTooltipText({
    input: ambientTodayReply?.totals.counters.input_tokens ?? undefined,
    output: ambientTodayReply?.totals.counters.output_tokens ?? undefined,
    inputMissingAttempts: ambientTodayReply?.totals.token_coverage?.input_gap_attempts,
    outputMissingAttempts: ambientTodayReply?.totals.token_coverage?.output_gap_attempts,
    cost: todayCost,
    pricedAttempts: apiSpend?.valued_attempts,
    unpricedAttempts: apiSpend?.unpriced_attempts,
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
    stale: ambientTodayStale && contextIdentityMatches,
    pending: contextIdentityMatches && measured?.newer_attempt_id !== undefined,
    asOf: measured?.observed_at ?? ambientTodayReply?.as_of,
  });
  const planCreditDetail = selectedOllamaPlanCreditDetail({ selectedRouteModel, selectedBindingId, topology,
    reply: ambientTodayReply, stale: ambientTodayStale });
  const stripProps: UsageStripAmbientProps = {
    contextTokens: contextInput !== null && contextInput !== undefined && contextLimit !== null && contextLimit !== undefined
      ? `${compact(contextInput)}/${compact(contextLimit)}`
      : contextInput !== null && contextInput !== undefined ? `${compact(contextInput)} used` : startupZero ? 0 : undefined,
    contextPercent: contextInput !== null && contextInput !== undefined && contextLimit !== null && contextLimit !== undefined && contextLimit > 0
      ? Number((contextInput / contextLimit * 100).toFixed(1)) : undefined,
    contextEstimated: contextIdentityMatches && measured?.status === 'estimated',
    contextPending: contextIdentityMatches && measured?.newer_attempt_id !== undefined,
    contextStale: ambientTodayStale && contextIdentityMatches,
    contextNoRequest: noRequest && !startupZero,
    contextWindowSource: contextIdentityMatches ? measured?.window_source : undefined,
    contextTooltip,
    windowNotice, onWindowNoticeDismiss: dismissWindowNotice,
    todayInput: ambientTodayReply?.totals.counters.input_tokens ?? undefined,
    todayOutput: ambientTodayReply?.totals.counters.output_tokens ?? undefined,
    todayCost,
    todayInputPartial: (ambientTodayReply?.totals.token_coverage?.input_gap_attempts ?? 0) > 0,
    todayOutputPartial: (ambientTodayReply?.totals.token_coverage?.output_gap_attempts ?? 0) > 0,
    todayTooltip,
    lane: laneInfo?.intendedClass,
    laneTooltip: [laneStripTooltipText(laneInfo?.intendedClass, laneInfo?.accountLabel, laneInfo?.billingLaneLabel), planCreditDetail].filter(Boolean).join(' · '),
    detailTooltip: usageDetailTooltipText(todayTooltip, client !== undefined),
    stale: ambientTodayStale,
    error: ambientTodayError ?? undefined,
    ready: client !== undefined,
  };
  const modalProps: UsageDiagnosticModalProps | null = client === undefined ? null : {
    client, open: modalOpen, onClose: close, returnFocusRef, query,
    ambientReply: ambientTodayReply, ambientError: ambientTodayError, ambientStale: ambientTodayStale,
    ambientLoading: ambientTodayLoading, refreshAmbient,
  };
  return { triggerRef, query, open, close, ambientTodayReply, ambientTodayError, ambientTodayStale, ambientTodayLoading, refreshAmbient, stripProps, modalProps, notReadyNotice: notReadyPulse > 0 };
}
