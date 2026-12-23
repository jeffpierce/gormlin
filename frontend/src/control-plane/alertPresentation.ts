import type { AlertEvent, AlertEventKind } from '../bridge/generated/alerts.gen';
import { stateFor, type PresentationState, type StateKind } from '../state-vocab';
import { reasonText } from './reasonText';

export type AlertAnnouncementLevel = 'polite' | 'assertive';
export interface AlertPresentation { readonly title: string; readonly body: string; readonly details: string; readonly state: PresentationState; readonly level: AlertAnnouncementLevel }
const loud = new Set<AlertEventKind>(['dag:task_holding', 'tokens:ceiling_reached', 'dag:task_failed', 'tokens:budget', 'goal:blocked', 'schedule:run_failed']);
const labels: Record<AlertEventKind, string> = {
  'dag:task_holding': 'A task parked on a hold', 'tokens:ceiling_reached': 'A ceiling was reached', 'dag:task_failed': 'A task failed',
  'dag:completed': 'A job finished',
  'tokens:budget': 'A conversation is near or over its token budget', 'agent:notify': 'An agent sent a notice',
  'goal:blocked': 'A goal is blocked', 'schedule:run_failed': 'A scheduled run did not finish',
};
const states: Record<AlertEventKind, StateKind> = {
  'dag:task_holding': 'holding', 'tokens:ceiling_reached': 'failed', 'dag:task_failed': 'failed', 'dag:completed': 'completed', 'tokens:budget': 'temporarily-degraded', 'agent:notify': 'healthy', 'goal:blocked': 'holding', 'schedule:run_failed': 'failed',
};
/** The worded cause of an event, if it has one. Source names and ids are not shown to the operator. */
export const alertDetails = (event: AlertEvent): string => !event.reason ? '' : event.event_kind === 'schedule:run_failed' ? event.reason : reasonText(event.reason);

export function alertPresentation(event: AlertEvent): AlertPresentation {
  if (event.policy_park_id) {
    return {
      // A money ceiling holds a model with no price although nothing was reached.
      title: event.reason === 'model_price_unavailable' ? 'A request is held: its model has no price' : 'A request reached its ceiling',
      body: 'This request is waiting for your ruling.',
      details: alertDetails(event),
      state: stateFor('holding'),
      level: 'assertive',
    };
  }
  // A hold's, blocked goal's or scheduled run's words come from the host, which words the OS toast from the same cause.
  const hostText = event.notice_title && event.notice_body ? { title: event.notice_title, body: event.notice_body } : undefined;
  const title = event.event_kind === 'agent:notify' && event.title ? event.title : labels[event.event_kind];
  const bodyByKind: Record<AlertEventKind, string> = {
    'dag:task_holding': 'Open the task to review why it paused.', 'tokens:ceiling_reached': 'A lane reached its configured ceiling. Open ceilings to review its current limit and usage.',
    'dag:task_failed': 'Open the task to inspect the failed attempt.', 'dag:completed': 'Open the run to review the completed work.',
    'tokens:budget': 'Turns are not held. Open usage to see each session against its budget.', 'agent:notify': event.reason ?? 'An agent sent a notice.',
    'goal:blocked': event.reason ?? 'Open the goal to resume or stop it.',
    'schedule:run_failed': event.reason ?? 'Open the schedule to see its last runs.',
  };
  return { title: hostText?.title ?? title, body: hostText?.body ?? bodyByKind[event.event_kind], details: alertDetails(event), state: stateFor(states[event.event_kind]), level: loud.has(event.event_kind) ? 'assertive' : 'polite' };
}

export function batchAlertAnnouncement(events: readonly AlertEvent[]): { readonly level: AlertAnnouncementLevel; readonly text: string } {
  const presentations = events.map(alertPresentation); const level = presentations.some((item) => item.level === 'assertive') ? 'assertive' : 'polite';
  const important = presentations.find((item) => item.level === 'assertive') ?? presentations[0];
  return { level, text: presentations.length === 1 ? important.title : `${presentations.length} new alert notifications observed. ${important.title}. Open Alerts for details.` };
}
export function eventLabel(kind: AlertEventKind): string { return labels[kind]; }
