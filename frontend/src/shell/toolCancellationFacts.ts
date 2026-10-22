import type { ShellToolCall } from './transcriptModel';

type LiveCall = Extract<ShellToolCall, { kind: 'live-tool-call' }>;
const object = (value: unknown): Record<string, unknown> | null =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : null;

/** Only a host-qualified cancellation of this exact invocation changes its
 * treatment. Error text and the enclosing turn's outcome are not evidence. */
export function isHostCancelledTool(call: LiveCall): boolean {
  const termination = object(object(call.resultMetadata)?.gormlin_tool_termination);
  return call.status === 'error' && call.toolCallId !== ''
    && termination?.source === 'internal/tools.Registry'
    && termination.tool_call_id === call.toolCallId
    && termination.outcome === 'cancelled' && termination.code === 'ERR-TOOL-CANCELLED';
}
