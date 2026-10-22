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

/** A completed event supplies the exact observed result, error, or unknown state. */
export function withLiveToolCallOutcome(
  message: ShellMessage,
  toolCallId: string,
  patch: {
    status: 'done' | 'error' | 'unknown';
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
