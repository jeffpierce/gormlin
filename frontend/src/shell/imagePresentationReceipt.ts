import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export type ImagePresentationSource = 'child_result' | 'generated' | 'tool';
export interface ImagePresentationContext { readonly conversationId?: string; readonly source: ImagePresentationSource }

const reported = new Set<string>();

function reportOnce(key: string, event: Parameters<typeof reportActiveUIEvent>[0]): void {
  if (reported.has(key)) return;
  if (reported.size >= 512) reported.delete(reported.values().next().value!);
  reported.add(key);
  reportActiveUIEvent(event);
}

function digest(uri: string): string {
  return uri.match(/^gormlin-objects:\/\/sha256\/[0-9a-f]{2}\/[0-9a-f]{2}\/([0-9a-f]{64})$/)?.[1] ?? '';
}

export function reportImagePresented(context: ImagePresentationContext, uri: string, size: number | null): void {
  const fields = { module: 'shell.transcript', object_digest: digest(uri), size_bytes: size, source: context.source };
  reportOnce(JSON.stringify(['presented', context.conversationId, uri, context.source]), {
    level: 'info', event: 'chat.image.presented', surface: 'chat', conversation_id: context.conversationId, fields,
  });
}

export function reportImageUnavailable(context: ImagePresentationContext, uri: string, size: number | null, cause: string): void {
  const fields = { module: 'shell.transcript', object_digest: digest(uri), size_bytes: size, source: context.source };
  reportOnce(JSON.stringify(['unavailable', context.conversationId, uri, context.source, cause]), {
    level: 'warn', event: 'chat.image.not_presented', surface: 'chat', conversation_id: context.conversationId, cause,
    fields: { ...fields, decision: 'show_typed_failure' },
  });
}
