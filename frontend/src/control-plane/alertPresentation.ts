import type { AlertEvent, AlertEventKind } from '../bridge/alertsWire';
import { stateFor, type PresentationState, type StateKind } from '../state-vocab';

export type AlertAnnouncementLevel = 'polite' | 'assertive';
export interface AlertPresentation { readonly title: string; readonly body: string; readonly details: string; readonly state: PresentationState; readonly level: AlertAnnouncementLevel }
const loud = new Set<AlertEventKind>(['dag:task_holding', 'tokens:ceiling_reached', 'dag:task_failed', 'tokens:budget']);
const labels: Record<AlertEventKind, string> = {
  'dag:task_holding': 'A task parked on a hold', 'tokens:ceiling_reached': 'A ceiling was reached', 'dag:task_failed': 'A task failed',
  'dag:completed': 'A job finished', 'dag:parked': 'A job parked with a verdict', 'roster:frame': 'A watched agent frame reported an error', 'tokens:summary': 'Cache writes spiked without a rise in calls',
  'tokens:budget': 'A conversation is near or over its token budget', 'agent:notify': 'An agent sent a notice',
};
const states: Record<AlertEventKind, StateKind> = {
  'dag:task_holding': 'holding', 'tokens:ceiling_reached': 'failed', 'dag:task_failed': 'failed', 'dag:completed': 'completed', 'dag:parked': 'holding', 'roster:frame': 'failed', 'tokens:summary': 'temporarily-degraded', 'tokens:budget': 'temporarily-degraded', 'agent:notify': 'healthy',
};
export const alertDetails = (event: AlertEvent): string => [event.source, event.task_id ? `task ${event.task_id}` : undefined, event.run_id ? `run ${event.run_id}` : undefined, event.attempt_id ? `attempt ${event.attempt_id}` : undefined, event.reason].filter(Boolean).join(' · ');

export function alertPresentation(event: AlertEvent): AlertPresentation {
  if (event.policy_park_id) {
    return {
      title: 'A request reached its ceiling',
      body: 'This request is waiting for your ruling.',
      details: alertDetails(event),
      state: stateFor('holding'),
      level: 'assertive',
    };
  }
  const title = event.event_kind === 'agent:notify' && event.title ? event.title : labels[event.event_kind];
  const bodyByKind: Record<AlertEventKind, string> = {
    'dag:task_holding': 'Open the task to review why it paused.', 'tokens:ceiling_reached': 'A lane reached its configured ceiling. Open ceilings to review its current limit and usage.',
    'dag:task_failed': 'Open the task to inspect the failed attempt.', 'dag:completed': 'Open the run to review the completed work.', 'dag:parked': 'Open the run to review its saved verdict.',
    'roster:frame': 'Review the saved report from the watched agent.', 'tokens:summary': 'Review the cache summary in usage details.', 'tokens:budget': 'Turns are not held. Open usage to see each session against its budget.', 'agent:notify': event.reason ?? 'An agent sent a notice.',
  };
  return { title, body: bodyByKind[event.event_kind], details: alertDetails(event), state: stateFor(states[event.event_kind]), level: loud.has(event.event_kind) ? 'assertive' : 'polite' };
}

export function batchAlertAnnouncement(events: readonly AlertEvent[]): { readonly level: AlertAnnouncementLevel; readonly text: string } {
  const presentations = events.map(alertPresentation); const level = presentations.some((item) => item.level === 'assertive') ? 'assertive' : 'polite';
  const important = presentations.find((item) => item.level === 'assertive') ?? presentations[0];
  return { level, text: presentations.length === 1 ? important.title : `${presentations.length} new alert notifications observed. ${important.title}. Open Alerts for details.` };
}
export function eventLabel(kind: AlertEventKind): string { return labels[kind]; }
