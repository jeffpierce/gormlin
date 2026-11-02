import { renderToStaticMarkup } from 'react-dom/server.browser';
import { projectConversationFrames } from '../../src/shell/conversationFrameProjection';
import { responseRows } from '../../src/shell/transcriptCanonical';
import { toolCallStatus } from '../../src/shell/layoutTranscriptPresentation';
import { toolResultPresentation } from '../../src/shell/toolResultPresentation';
import { useLayoutToolCalls } from '../../src/shell/useLayoutToolCalls';
import type { ConversationFrame } from '../../src/bridge/generated/conversation.gen';
import type { ShellToolCall } from '../../src/shell/transcriptModel';
import type { TranscriptToolCallSegment } from '../../src/shell/Transcript';

function Row({ segment }: { segment: TranscriptToolCallSegment<ShellToolCall> }) {
  return useLayoutToolCalls()(segment);
}

export function projectToolResult(result: Record<string, unknown>, cold: boolean) {
  const toolID = String(result.tool_call_id);
  const start = { tool_call_id: toolID, name: 'exec', arguments: { command: 'observed command' } };
  const content = result.content as { blocks: { type: string; text: string }[] };
  const failed = result.is_error === true;
  const flatResult = { tool_call_id: toolID, is_error: failed, result_metadata: result.metadata,
    ...(failed ? { error: { code: 'tool-error', message: content.blocks[0].text, content } } : { result: content }) };
  const frames = [start, flatResult].map((delta, index) => ({ frame_id: `frame-${index}`, conversation_id: 'conversation',
    conversation_sequence: index + 1, operation_id: 'operation', schema_version: 'gormlin.message.stream.v1',
    created_at: '2026-10-18T12:03:04Z', payload: { event_type: index === 0 ? 'tool.started' : 'tool.completed', delta } })) as ConversationFrame[];
  const rows = cold ? responseRows({ blocks: [{ type: 'tool_use', tool_call: { id: toolID, name: 'exec', arguments: start.arguments } },
    { type: 'tool_result', tool_result: JSON.parse(JSON.stringify(result)) }] })
    : projectConversationFrames([], frames, new Set(['operation'])).messages;
  const segment = rows.flatMap((message) => message.segments).find((item) => item.kind === 'tool-call' && item.toolCall.kind === 'live-tool-call');
  if (segment?.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call') throw new Error('actual tool projection missing');
  return { call: segment.toolCall, presentation: toolResultPresentation(segment.toolCall), state: toolCallStatus(segment.toolCall),
    html: renderToStaticMarkup(<Row segment={segment} />) };
}
