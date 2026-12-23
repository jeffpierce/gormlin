import type { HeartbeatOccurrence } from '../bridge/generated/heartbeat.gen';

const active = new Set(['queued', 'running', 'operator_wait', 'cancelling']);

// restartHold marks an occurrence this host reconstructed from the schedule's
// saved record at load: it may already have run in the earlier process, so the
// operator can always release it explicitly.
const restartHold = (o: HeartbeatOccurrence): boolean => o.execution?.reason === 'process_restart_before_run';

export function executionLabel(o: HeartbeatOccurrence): string | undefined {
  const state = o.execution?.state;
  switch (state) {
    case 'enrolled': return 'Awaiting dispatch';
    case 'queued': return 'Queued for execution';
    case 'running': return 'Running';
    case 'operator_wait': return 'Waiting for operator';
    case 'cancelling': return 'Cancelling';
    case 'completed': return 'Completed';
    case 'failed': return 'Failed';
    case 'cancelled': return 'Cancelled';
    case 'held': return 'Held';
    case 'interrupted': return restartHold(o)
      ? 'Interrupted by restart. It may already have run; releasing it could run it again.' : 'Interrupted';
    case 'stopped': return 'Stopped before dispatch';
    case 'removed': return 'Removed before delivery';
    case 'delivery_failed': return `Delivery failed${o.execution?.reason ? ` — ${o.execution.reason.replace(/_/g, ' ')}` : ''}`;
    case 'unavailable': return `Execution source unavailable${o.execution?.reason ? ` — ${o.execution.reason.replace(/_/g, ' ')}` : ''}`;
    case 'partial': return `Execution partly observed${o.execution?.reason ? ` — ${o.execution.reason.replace(/_/g, ' ')}` : ''}`;
    case 'observation_failed': return `Execution observation failed${o.execution?.reason ? ` — ${o.execution.reason.replace(/_/g, ' ')}` : ''}`;
    default: return undefined;
  }
}

export function canReleaseOccurrence(o: HeartbeatOccurrence): boolean {
  if (o.resolution === 'completed' || o.resolution === 'operator_released') return false;
  if (restartHold(o)) return true;
  if (o.resolution === 'interrupted') return false;
  const state = o.execution?.state;
  if (state && (active.has(state) || state === 'unavailable' || state === 'partial' || state === 'observation_failed' || state === 'completed' || state === 'interrupted')) return false;
  if (state === 'failed' || state === 'cancelled' || state === 'held' || state === 'stopped' || state === 'enrolled' || state === 'removed' || state === 'delivery_failed') return true;
  return o.resolution === 'failed' || o.resolution === 'cancelled' || o.resolution === 'held' || o.state === 'held';
}
