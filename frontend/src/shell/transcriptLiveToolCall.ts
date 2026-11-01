import type { BrowserNavigationReceiptSummary, ShellMessage, ToolResultBlock } from './transcriptModel';

/** A progress event updates only the observed tool invocation. */
export function withLiveToolCallNote(message: ShellMessage, toolCallId: string, note: string): ShellMessage {
  return {
    ...message,
    segments: message.segments.map((segment) => {
      if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call') return segment;
      if (segment.toolCall.toolCallId !== toolCallId) return segment;
      return { ...segment, toolCall: { ...segment.toolCall, note } };
    }),
  };
}

/** A later start with the same ID may carry the completed arguments. */
export function withLiveToolCallStart(message: ShellMessage, toolCallId: string, patch: {
  name: string; arguments: unknown; action?: string; target?: string;
}): ShellMessage {
  const score = (value: unknown): number => typeof value === 'object' && value !== null
    ? Object.keys(value).length : value === undefined || value === null || value === '' ? 0 : 1;
  return {
    ...message,
    segments: message.segments.map((segment) => {
      if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call' || segment.toolCall.toolCallId !== toolCallId) return segment;
      const richer = score(patch.arguments) >= score(segment.toolCall.arguments) && score(patch.arguments) > 0;
      const action = patch.action || segment.toolCall.action;
      const target = patch.target && (richer || !segment.toolCall.target || segment.toolCall.target === 'arguments provided')
        ? patch.target : segment.toolCall.target;
      return { ...segment, toolCall: { ...segment.toolCall,
        name: patch.name || segment.toolCall.name,
        arguments: richer ? patch.arguments : segment.toolCall.arguments,
        ...(action === undefined ? {} : { action }), ...(target === undefined ? {} : { target }),
      } };
    }),
  };
}

export function mergeLiveToolCallStart(rows: ShellMessage[], indexes: ReadonlyMap<string, number>, toolCallId: string, patch: {
  name: string; arguments: unknown; action?: string; target?: string;
}): boolean {
  const index = indexes.get(toolCallId);
  if (index === undefined || rows[index] === undefined) return false;
  rows[index] = withLiveToolCallStart(rows[index], toolCallId, patch);
  return true;
}

/** A completed event supplies the exact observed result, error, or unobserved state. */
export function withLiveToolCallOutcome(
  message: ShellMessage,
  toolCallId: string,
  patch: {
    status: 'done' | 'error' | 'unobserved';
    result?: string;
    errorMessage?: string;
    durationMs?: number;
    blocks?: readonly ToolResultBlock[];
    navigationReceipt?: BrowserNavigationReceiptSummary;
    resultMetadata?: unknown;
    originalResult?: import('./transcriptModel').ToolResultArtifactRef;
    structuredContent?: unknown;
    note?: string;
  },
): ShellMessage {
  return {
    ...message,
    segments: message.segments.map((segment) => {
      if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call') return segment;
      if (segment.toolCall.toolCallId !== toolCallId) return segment;
      return { ...segment, toolCall: { ...segment.toolCall, ...patch } };
    }),
  };
}
