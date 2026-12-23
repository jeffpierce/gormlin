import type { AlertEvent } from '../bridge/generated/alerts.gen';

/**
 * Where an alert's open control goes. The Alerts list labels its button from
 * this and the shell navigates by it (shell/useWorkspacePanels.tsx), so the
 * label always names the place the click reaches.
 */
export type AlertDestination = 'policy_park' | 'hold' | 'run' | 'conversation' | 'schedule' | 'ceilings' | 'notifications';

/** An event naming its hold exactly: run, task, attempt, hold and generation. */
export type HoldAlertEvent = AlertEvent & {
  readonly run_id: string; readonly task_id: string; readonly attempt_id: string; readonly hold_id: string; readonly hold_generation: number;
};

/** True when the event names its hold exactly, so the hold opens on the Board; any other run event opens its run in Jobs. */
export function namesHold(event: AlertEvent): event is HoldAlertEvent {
  return Boolean(event.run_id && event.task_id && event.attempt_id && event.hold_id && event.hold_generation);
}

export function alertDestination(event: AlertEvent): AlertDestination {
  if (event.policy_park_id) return 'policy_park';
  if (event.run_id) return namesHold(event) ? 'hold' : 'run';
  // A blocked goal opens its conversation, whose goal panel shows the cause with Resume and Stop.
  if (event.event_kind === 'goal:blocked' && event.conversation_id) return 'conversation';
  // A schedule is seen with its runs under its agent in Admin, Agents.
  if (event.event_kind === 'schedule:run_failed' && event.standing_agent_id) return 'schedule';
  return event.event_kind === 'tokens:ceiling_reached' ? 'ceilings' : 'notifications';
}

export const ALERT_DESTINATION_LABEL: Readonly<Record<AlertDestination, string>> = {
  policy_park: 'Open Board', hold: 'View hold', run: 'View run', conversation: 'Open conversation', schedule: 'View schedule',
  ceilings: 'View ceilings', notifications: 'View notifications',
};
