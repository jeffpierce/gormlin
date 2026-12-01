import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export type ImagePresentationSource = 'child_result' | 'generated' | 'tool';
export interface ImagePresentationContext { readonly conversationId?: string; readonly source: ImagePresentationSource }

const reported = new Set<string>();
const MAX_PRESENTATION_RECEIPTS = 50_000;

function reportOnce(key: string, event: Parameters<typeof reportActiveUIEvent>[0]): void {
  if (reported.has(key)) return;
  if (reported.size >= MAX_PRESENTATION_RECEIPTS) reported.delete(reported.values().next().value!);
  reported.add(key);
  reportActiveUIEvent(event);
}

function digest(uri: string): string {
  return uri.match(/^gormlin-objects:\/\/sha256\/[0-9a-f]{2}\/[0-9a-f]{2}\/([0-9a-f]{64})$/)?.[1] ?? '';
}

export function reportImagePresented(context: ImagePresentationContext, uri: string, size: number | null, rowKey?: string): void {
  const fields = { module: 'shell.transcript', object_digest: digest(uri), size_bytes: size, source: context.source };
  reportOnce(JSON.stringify(['presented', context.conversationId, rowKey ?? '', digest(uri) || uri, context.source]), {
    level: 'info', event: 'chat.image.presented', surface: 'chat', conversation_id: context.conversationId, fields,
  });
}

export function reportImageUnavailable(context: ImagePresentationContext, uri: string, size: number | null, cause: string, rowKey?: string): void {
  const fields = { module: 'shell.transcript', object_digest: digest(uri), size_bytes: size, source: context.source };
  reportOnce(JSON.stringify(['unavailable', context.conversationId, rowKey ?? '', digest(uri) || uri, context.source]), {
    level: 'warn', event: 'chat.image.not_presented', surface: 'chat', conversation_id: context.conversationId, cause,
    fields: { ...fields, decision: 'show_typed_failure' },
  });
}
