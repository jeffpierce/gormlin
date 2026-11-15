import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { AlertChannel, AlertEventKind, AlertsView, AlertEvent, AlertCeiling, AlertApplyReceipt } from '../bridge/generated/alerts.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type StateKind } from '../state-vocab';
import './AlertsCeilingsSurface.css';
import type { AlertNotifications } from './useAlertNotifications';
import { AlertActivity } from './AlertActivity';
import type { ActivationNotice } from './alertActivation';
import { AlertBadgePreview } from './AlertBadgePreview';
import { AlertChannelNotes } from './AlertChannelNotes';
import { requestLimitScopeKey } from '../bridge/configClient';
import { TimeCeilingRow } from './TimeCeilingRow';
import { ceilingLaneText, MoneyCeilingRow, MoneyReasonRow } from './MoneyCeilingRow';
import { dateText } from './DAGJobsShared';

/** When the ceilings were read, and why some are missing when the host reports a partial view. */
const observedText = (view: AlertsView): string => view.completeness === 'complete'
  ? `Observed ${dateText(view.as_of)}.`
  : `Observed ${dateText(view.as_of)}; some ceiling details are unavailable${view.reason ? `: ${view.reason}` : '.'}`;

const EVENTS: readonly { kind: AlertEventKind; label: string }[] = [
  { kind: 'dag:task_holding', label: 'A task parked on a hold' },
  { kind: 'tokens:ceiling_reached', label: 'A request ceiling was reached' },
  { kind: 'dag:task_failed', label: 'A task failed' },
  { kind: 'dag:completed', label: 'A job finished' },
  { kind: 'tokens:budget', label: 'A conversation reached 80% or 100% of its token budget' },
  { kind: 'agent:notify', label: 'An agent sent you a notice' },
  { kind: 'goal:blocked', label: 'A goal is blocked and waits for you' },
];
const CHANNELS: readonly { key: AlertChannel; label: string }[] = [
  { key: 'in_app', label: 'In-app' }, { key: 'badge', label: 'Badge' }, { key: 'os_toast', label: 'OS toast' }, { key: 'discord', label: 'Discord' },
];
const prefKey = (kind: AlertEventKind, channel: AlertChannel) => `${kind}/${channel}`;
function ChannelToggle({ label, enabled, supported, busy, onClick }: { readonly label: string; readonly enabled?: boolean; readonly supported?: boolean; readonly busy: boolean; readonly onClick: () => void }) {
  const unavailable = supported === false; const unreported = !unavailable && (enabled === undefined || supported === undefined);
  const state = unavailable ? 'unavailable' : !unreported && enabled ? 'healthy' : 'no-data';
  const word = unavailable ? 'Unavailable' : unreported ? 'Not reported' : enabled ? 'On' : 'Off';
  return <button type="button" className={`alertsCeilings__toggle ${!unreported && !unavailable && enabled ? 'is-on' : ''}`} aria-pressed={unreported || unavailable ? undefined : enabled} aria-label={`${label}: ${word}`} disabled={unavailable || unreported || busy} onClick={onClick}>
    <span aria-hidden="true"><StatusIndicator state={stateFor(state)} showWord={false} inheritColor /></span><span>{word}</span>
  </button>;
}

function usagePercent(ceiling: AlertCeiling): number | undefined {
  const limit = ceiling.rule?.request_limit; const used = ceiling.summary?.occupied;
  if (!ceiling.rule?.enabled || limit === undefined || limit <= 0 || used === undefined || used < 0 || ceiling.summary?.completeness !== 'complete') return undefined;
  return Math.min(100, Math.max(0, (used / limit) * 100));
}

// Request-count units follow the rule's own UTC window rather than implying a
// recurring vendor reset or a fixed period.
function windowPeriodLabel(startIso: string, endIso: string): string | undefined {
  const start = Date.parse(startIso); const end = Date.parse(endIso);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return undefined;
  const hours = (end - start) / 3_600_000;
  if (Math.abs(hours - 1) < 0.05) return 'hour';
  if (Math.abs(hours - 24) < 1) return 'day';
  if (Math.abs(hours - 168) < 2) return 'week';
  if (Math.abs(hours - 720) < 24 || Math.abs(hours - 744) < 24) return 'month';
  return hours >= 1 ? `${Math.round(hours)}h` : undefined;
}

function ceilingUnit(ceiling: AlertCeiling): string {
  const rule = ceiling.rule;
  if (!rule) return 'no rule';
  const period = windowPeriodLabel(rule.window_start, rule.window_end);
  return period ? `requests / ${period}` : 'requests';
}

// The lane marker is a real observed status, not decoration: healthy/holding/
// failed reflect this row's own usagePercent, never a lane-identity colour.
function ceilingMarkerKind(ceiling: AlertCeiling): StateKind {
  const percent = usagePercent(ceiling);
  if (percent === undefined) return 'no-data';
  if (percent >= 100) return 'failed';
  if (percent >= 80) return 'holding';
  return 'healthy';
}

function CeilingRow({ ceiling }: { readonly ceiling: AlertCeiling }) {
  const percent = usagePercent(ceiling); const rule = ceiling.rule; const binding = ceiling.target;
  const used = ceiling.summary?.completeness === 'complete' ? `${ceiling.summary.occupied} occupied` : 'not measured';
  const ceilingValue = rule ? rule.enabled ? String(rule.request_limit) : 'disabled' : 'no rule';
  const reason = ceiling.reason || ceiling.summary?.reason || 'Host action is not observed.';
  const moneyCeilings = ceiling.money_ceilings?.length ? ceiling.money_ceilings : ceiling.money_rule ? [{ rule: ceiling.money_rule, summary: ceiling.money_summary, reason: ceiling.money_reason }] : [];
  // With no money entry the host's money reason (an unusable saved rule) has no row of its own to carry it.
  const moneyReason = moneyCeilings.length === 0 ? ceiling.money_reason : undefined;
  const showCount = Boolean(rule || (!ceiling.time_rule && !ceiling.time_reason && moneyCeilings.length === 0 && !moneyReason));
  return <>{showCount && <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor(ceilingMarkerKind(ceiling))} showWord={false} /><span><strong>{binding.label || binding.model}</strong><small>{ceilingLaneText(binding, 'Requests')}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">{ceilingUnit(ceiling)}</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">{ceilingValue}</span></span>
    <span className="alertsCeilings__used" role="cell">{percent === undefined ? <span className="alertsCeilings__unknownValue">{used}</span> : <><span className="alertsCeilings__track" role="progressbar" aria-label={`Request ceiling for ${binding.label || binding.model}`} aria-valuetext={`${used} of ${rule!.request_limit} requests`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}><span style={{ width: `${percent}%` }} /></span><span>{used}</span></>}</span>
    <span className="alertsCeilings__onHit" role="cell">{reason}</span>
  </div>}{(ceiling.time_rule || ceiling.time_reason) && <TimeCeilingRow ceiling={ceiling} />}{moneyCeilings.map((money, index) => <MoneyCeilingRow key={`${money.rule.policy_id}-${money.rule.currency}-${index}`} target={ceiling.target} ceiling={money} />)}{moneyReason && <MoneyReasonRow target={ceiling.target} reason={moneyReason} />}</>;
}

export function AlertsCeilingsSurface({ client, active, notifications, activation, onOpenEvent, onOpenUsage }: { readonly client: HostClient; readonly active: boolean; readonly onOpenUsage?: () => void; readonly notifications?: AlertNotifications; readonly activation?: ActivationNotice | null; readonly onOpenEvent?: (event: AlertEvent) => void }) {
  const [localView, setView] = useState<AlertsView | null>(null);
  const view = notifications ? notifications.view : localView;
  const externalRefresh = notifications?.refresh;
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [reading, setReading] = useState(false);
  const saveInFlight = useRef(false);
  const readInFlight = useRef(false);
  const readEpoch = useRef(0);
  const refresh = useCallback(async (clearError = true) => {
    if (externalRefresh) { if (clearError) setError(''); readInFlight.current = true; setReading(true); try { await externalRefresh(); } finally { readInFlight.current = false; setReading(false); } return; }
    const epoch = ++readEpoch.current;
    readInFlight.current = true;
    setReading(true);
    if (clearError) setError('');
    try {
      const result = await client.readAlerts();
      if (epoch === readEpoch.current) setView(result);
    } catch (cause) {
      if (epoch === readEpoch.current) setError(cause instanceof Error ? cause.message : 'Alerts authority did not answer.');
    } finally {
      if (epoch === readEpoch.current) { readInFlight.current = false; setReading(false); }
    }
  }, [client, externalRefresh]);
  useEffect(() => {
    setView(null);
    if (active && !externalRefresh) void refresh();
    return () => { ++readEpoch.current; };
  }, [active, refresh, externalRefresh]);
  const preferences = useMemo(() => new Map(view?.preferences.map((item) => [prefKey(item.event_kind, item.channel), item.enabled])), [view]);
  const channels = useMemo(() => new Map(view?.channels.map((item) => [item.channel, item])), [view]);
  const badge = view?.badge;
  const toggle = async (kind: AlertEventKind, channel: AlertChannel) => {
    const key = prefKey(kind, channel);
    const enabled = preferences.get(key);
    if (!active || !view || notifications?.stale || saveInFlight.current || readInFlight.current || enabled === undefined || channels.get(channel)?.supported !== true) return;
    saveInFlight.current = true;
    setSaving(true);
    setError('');
    try {
      const receipt: AlertApplyReceipt = await client.applyAlertPreference({ expected_revision: view.revision, event_kind: kind, channel, enabled: !enabled });
      await refresh(false);
      if (receipt.outcome !== 'applied') setError((current) => [receipt.message || 'Alert preference was not applied.', current].filter(Boolean).join(' '));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Alert preference could not be saved.');
      await refresh(false);
    } finally { saveInFlight.current = false; setSaving(false); }
  };
  return <section className="alertsCeilings" aria-labelledby="alerts-ceilings-heading">
    <header className="adminView__pageHeader"><h1 id="alerts-ceilings-heading">Alerts &amp; Ceilings</h1><p title="Choose which events reach you when the window isn’t focused, and review the ceiling for each lane.">Pick which events reach you and review each lane's ceiling.</p></header>
    {error && <p className="alertsCeilings__error" role="alert"><CodedMessage text={error} /></p>}
    <AlertBadgePreview badge={badge} capability={channels.get('badge')} stale={notifications?.stale ?? !view} />
    {onOpenEvent && <AlertActivity view={view} loading={!view && !error} stale={notifications?.stale} activation={activation} onOpenEvent={onOpenEvent} />}
    <section className="alertsCeilings__block" aria-labelledby="alerts-matrix-heading"><div className="alertsCeilings__sectionTitle"><h2 id="alerts-matrix-heading">Which events reach which channel</h2></div><div className="alertsCeilings__matrix" role="table" tabIndex={0} aria-label="Alert event channel preferences"><div className="alertsCeilings__matrixRow alertsCeilings__matrixHead" role="row"><span role="columnheader">Event</span>{CHANNELS.map((channel) => <span key={channel.key} role="columnheader">{channel.label}</span>)}</div>{EVENTS.map((event) => <div className="alertsCeilings__matrixRow" role="row" key={event.kind}><span className="alertsCeilings__event" role="rowheader"><strong>{event.label}</strong></span>{CHANNELS.map((channel) => { const key = prefKey(event.kind, channel.key); return <span role="cell" className="alertsCeilings__channel" key={channel.key}><ChannelToggle label={`${event.label}: ${channel.label}`} enabled={view ? preferences.get(key) : undefined} supported={view ? channels.get(channel.key)?.supported : undefined} busy={!active || saving || reading || Boolean(notifications?.stale)} onClick={() => void toggle(event.kind, channel.key)} /></span>; })}</div>)}</div><div className="alertsCeilings__legend"><span><StatusIndicator state={stateFor('healthy')} showWord={false} inheritColor /><span>On</span></span><span><StatusIndicator state={stateFor('no-data')} showWord={false} inheritColor /><span>Off or not reported</span></span><span><StatusIndicator state={stateFor('unavailable')} showWord={false} inheritColor /><span>Unsupported by host</span></span></div><AlertChannelNotes channels={view?.channels} /></section>
    <section className="alertsCeilings__block" aria-labelledby="alerts-ceilings-heading-table"><div className="alertsCeilings__sectionTitle"><h2 id="alerts-ceilings-heading-table" tabIndex={-1}>Ceilings, per lane</h2></div><div className="alertsCeilings__ceilingTable" role="table" tabIndex={0} aria-label="Observed ceilings by lane"><div className="alertsCeilings__ceilingRow alertsCeilings__ceilingHead" role="row"><span role="columnheader">Lane</span><span role="columnheader">Measured in</span><span role="columnheader">Ceiling</span><span role="columnheader">Used this period</span><span role="columnheader">When it’s reached</span></div>{view?.ceilings.length ? view.ceilings.map((ceiling) => <CeilingRow key={requestLimitScopeKey(ceiling.target.scope)} ceiling={ceiling} />) : <div role="row"><span role="cell" aria-colspan={5} className="alertsCeilings__empty">{!view ? reading ? 'Reading host ceilings…' : 'Host ceilings are unavailable.' : view.completeness === 'partial' ? view.reason || 'Current model inventory is unavailable.' : view.reason || 'No model routes with an observed model are active.'}</span></div>}</div><div className="alertsCeilings__observation"><button type="button" className="alertsCeilings__refresh" onClick={() => void refresh()} disabled={!active || saving || reading}>Refresh</button>{onOpenUsage && <button type="button" className="alertsCeilings__refresh" onClick={onOpenUsage}>Review usage</button>}<p className="alertsCeilings__asOf">{view ? observedText(view) : 'Host ceiling state is unavailable.'}</p></div></section>
  </section>;
}
