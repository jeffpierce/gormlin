import type { RequestTarget, RequestLimitRule, RequestPolicySummary, TimeLimitRule, TimePolicySummary, MoneyLimitRule, MoneyPolicySummary } from './requestPolicyWire';

export type AlertEventKind = 'dag:task_holding' | 'tokens:ceiling_reached' | 'dag:task_failed' | 'dag:completed' | 'dag:parked' | 'roster:frame' | 'tokens:summary' | 'tokens:budget' | 'agent:notify';
export type AlertChannel = 'in_app' | 'badge' | 'os_toast' | 'discord';
export interface AlertPreference { readonly event_kind: AlertEventKind; readonly channel: AlertChannel; readonly enabled: boolean }
export interface AlertChannelCapability { readonly channel: AlertChannel; readonly supported: boolean; readonly reason: string; readonly degraded?: boolean }
export interface AlertDeliveryReceipt { readonly state: 'pending' | 'sending' | 'delivered' | 'failed' | 'interrupted' | 'skipped_startup' | 'skipped_disabled'; readonly observed_at?: string; readonly reason?: string }
export interface AlertEvent { readonly hold_id?: string; readonly hold_generation?: number; readonly policy_park_id?: string; readonly operation_id?: string; readonly conversation_id?: string; readonly id: string; readonly event_kind: AlertEventKind; readonly source: string; readonly run_id?: string; readonly task_id?: string; readonly attempt_id?: string; readonly reason?: string; readonly title?: string; readonly observed_at: string; readonly discord_delivery?: AlertDeliveryReceipt }
export interface AlertMoneyCeiling { readonly rule: MoneyLimitRule; readonly summary?: MoneyPolicySummary; readonly reason?: string }
export interface AlertCeiling { readonly target: RequestTarget; readonly rule?: RequestLimitRule; readonly summary?: RequestPolicySummary; readonly time_rule?: TimeLimitRule; readonly time_summary?: TimePolicySummary; readonly time_reason?: string; readonly money_ceilings?: readonly AlertMoneyCeiling[]; readonly money_rule?: MoneyLimitRule; readonly money_summary?: MoneyPolicySummary; readonly money_reason?: string; readonly reason?: string }
export interface AlertBadge { readonly waiting_count: number; readonly ceiling_stopped: boolean; readonly observed: boolean; readonly reason?: string }
/** What the host resolved one clicked OS notification to. `available` is the exact event; `settled` and `replaced` name a hold that moved on; `unavailable` means the target could not be established. */
export type AlertActivationTarget = 'available' | 'settled' | 'replaced' | 'unavailable';
/** One resolved OS notification activation. `sequence` is monotonic per host process, so a consumer knows whether it has already acted on this one. */
export interface AlertActivation { readonly sequence: number; readonly event_id: string; readonly event_kind?: AlertEventKind; readonly hold_id?: string; readonly hold_generation?: number; readonly current_hold_generation?: number; readonly hold_state?: string; readonly run_id?: string; readonly task_id?: string; readonly attempt_id?: string; readonly policy_park_id?: string; readonly operation_id?: string; readonly conversation_id?: string; readonly target: AlertActivationTarget; readonly reason?: string; readonly received_at: string; readonly window_focus: string }
export interface AlertsView { readonly badge?: AlertBadge; readonly activation?: AlertActivation; readonly revision: number; readonly preferences: readonly AlertPreference[]; readonly channels: readonly AlertChannelCapability[]; readonly events: readonly AlertEvent[]; readonly ceilings: readonly AlertCeiling[]; readonly as_of: string; readonly completeness: string; readonly reason?: string }
export interface AlertApplyReceipt { readonly expected_revision: number; readonly resulting_revision: number; readonly outcome: string; readonly message: string }
export interface AlertsClient {
  readonly readAlerts: () => Promise<AlertsView>;
  readonly applyAlertPreference: (payload: { readonly expected_revision: number; readonly event_kind: AlertEventKind; readonly channel: AlertChannel; readonly enabled: boolean }) => Promise<AlertApplyReceipt>;
}
