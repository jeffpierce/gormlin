import type { TranscriptMessage, TranscriptSegment, TranscriptToolCallContext } from './Transcript';

export function markdownText<TToolCall>(segments: readonly TranscriptSegment<TToolCall>[]): string {
  const parts: string[] = [];
  for (const segment of segments) {
    if (segment.kind === 'text' || segment.kind === 'inbox') parts.push(segment.text);
    if (segment.kind === 'input-item') parts.push(markdownText(segment.segments));
  }
  return parts.filter((part) => part !== '').join('\n\n');
}

function contentBlocks<TToolCall>(segments: readonly TranscriptSegment<TToolCall>[]): Record<string, unknown>[] {
  const blocks: Record<string, unknown>[] = [];
  for (const segment of segments) {
    if (segment.kind === 'text') blocks.push({ type: 'text', text: segment.text });
    if (segment.kind === 'image' && !segment.generated) blocks.push({ type: 'image', uri: segment.block.uri,
      media_type: segment.block.mediaType, filename: segment.block.filename, size: segment.block.size });
    if (segment.kind === 'file') blocks.push({ type: 'document', uri: segment.block.uri, media_type: segment.block.mediaType,
      filename: segment.block.filename, size: segment.block.size });
    if (segment.kind === 'inbox') {
      if (segment.text !== '') blocks.push({ type: 'text', text: segment.text });
      for (const image of segment.images) blocks.push({ type: 'image', uri: image.uri, media_type: image.mediaType,
        filename: image.filename, size: image.size });
      for (const file of segment.files ?? []) blocks.push({ type: 'document', uri: file.uri, media_type: file.mediaType,
        filename: file.filename, size: file.size });
    }
    if (segment.kind === 'input-item') blocks.push(...contentBlocks(segment.segments));
  }
  return blocks;
}

export function transcriptSendAgainSource<TToolCall>(messages: readonly TranscriptMessage<TToolCall>[],
  operationId: string | undefined, conversationId: string | undefined): TranscriptToolCallContext {
  if (!operationId) return { conversationId };
  const source = messages.find((message) => message.role === 'user' && message.chronology?.operationId === operationId);
  if (!source) return { operationId, conversationId };
  return { operationId, conversationId, sourceMessageId: source.chronology?.hostMessageId ?? source.id,
    sourceText: markdownText(source.segments), sourceContentBlocks: contentBlocks(source.segments) };
}
