import type { ShellMessage, ShellToolCall } from './transcriptModel';
import { stateFor } from '../state-vocab';
import { isHostCancelledTool } from './toolCancellationFacts';
import { asRefusalCause, refusalPresentation } from '../bridge/refusalCause';
export { transcriptRevision } from './transcriptRevision';
export function toolCallStatus(toolCall: ShellToolCall, observedStatus?: 'running' | 'done' | 'error' | 'unobserved') {
  if (toolCall.kind === 'palace-context-notice') return stateFor('temporarily-degraded');
  // A host NOTICE-* row reports a degraded-but-working condition, not a failure.
  if (toolCall.kind === 'typed-error') return refusalPresentation(asRefusalCause(toolCall.causeType))?.state ?? stateFor(toolCall.code.startsWith('NOTICE-') ? 'temporarily-degraded' : 'failed');
  if (toolCall.kind === 'live-tool-call') {
    if (isHostCancelledTool(toolCall)) return stateFor('cancelled');
    switch (observedStatus ?? toolCall.status) {
      case 'running': return stateFor('running');
      case 'done': return stateFor('completed');
      case 'error': return stateFor('failed');
      case 'unobserved': return stateFor('no-data');
    }
    return stateFor('no-data');
  }
  switch (toolCall.outcome) {
    case 'completed': return stateFor('completed');
    case 'failed': return stateFor('failed');
    case 'held': return stateFor('holding');
    case 'cancelled': return stateFor('cancelled');
    case 'interrupted': return stateFor('interrupted');
    default: return stateFor('no-data');
  }
}
