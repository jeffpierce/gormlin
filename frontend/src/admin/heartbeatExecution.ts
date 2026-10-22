import type { HeartbeatOccurrence } from '../bridge/heartbeatWire';

const active = new Set(['queued', 'running', 'operator_wait', 'cancelling']);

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
    case 'uncertain': return 'Outcome uncertain';
    case 'stopped': return 'Stopped before dispatch';
    case 'removed': return 'Removed before delivery';
    case 'delivery_failed': return `Delivery failed${o.execution?.reason ? ` — ${o.execution.reason.replace(/_/g, ' ')}` : ''}`;
    case 'unknown': return 'Execution state unavailable';
    default: return undefined;
  }
}

export function canReleaseOccurrence(o: HeartbeatOccurrence): boolean {
  if (o.resolution === 'completed' || o.resolution === 'operator_released' || o.resolution === 'uncertain') return false;
  const state = o.execution?.state;
  if (state && (active.has(state) || state === 'unknown' || state === 'completed' || state === 'uncertain')) return false;
  if (state === 'failed' || state === 'cancelled' || state === 'held' || state === 'stopped' || state === 'enrolled' || state === 'removed' || state === 'delivery_failed') return true;
  return o.resolution === 'failed' || o.resolution === 'cancelled' || o.resolution === 'held' || o.state === 'held';
}
