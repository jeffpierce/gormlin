import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export type ImagePresentationSource = 'child_result' | 'generated' | 'tool';
export interface ImagePresentationContext { readonly conversationId?: string; readonly source: ImagePresentationSource }

const reported = new Set<string>();
const pendingFailures = new Map<string, { timer: ReturnType<typeof setTimeout>; repeats: number; send: () => void }>();

function reportOnce(key: string, event: Parameters<typeof reportActiveUIEvent>[0]): void {
  if (reported.has(key)) return;
  if (reported.size >= 512) reported.delete(reported.values().next().value!);
  reported.add(key);
  reportActiveUIEvent(event);
}

export async function imageURIHash(uri: string): Promise<string> {
  const objectDigest = uri.match(/^gormlin-objects:\/\/sha256\/[0-9a-f]{2}\/[0-9a-f]{2}\/([0-9a-f]{64})$/)?.[1];
  if (objectDigest) return objectDigest;
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) throw new Error('sha256_unavailable');
  const hash = await subtle.digest('SHA-256', new TextEncoder().encode(uri));
  return [...new Uint8Array(hash)].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

export function reportImagePresented(context: ImagePresentationContext, uri: string, size: number | null): void {
  void imageURIHash(uri).then((objectDigest) => {
    clearPending(context, objectDigest);
    const fields = { module: 'shell.transcript', object_digest: objectDigest, size_bytes: size, source: context.source };
    reportOnce(JSON.stringify(['presented', context.conversationId, objectDigest, context.source]), {
      level: 'info', event: 'chat.image.presented', surface: 'chat', conversation_id: context.conversationId, fields,
    });
  }).catch(() => undefined);
}

export function reportImageUnavailable(context: ImagePresentationContext, uri: string, size: number | null, cause: string): void {
  void imageURIHash(uri).then((objectDigest) => {
    const fields = { module: 'shell.transcript', object_digest: objectDigest, size_bytes: size, source: context.source };
    const key = JSON.stringify([context.conversationId, objectDigest, context.source, cause]);
    const send = () => reportOnce(JSON.stringify(['unavailable', key]), {
      level: 'warn', event: 'chat.image.not_presented', surface: 'chat', conversation_id: context.conversationId, cause,
      fields: { ...fields, decision: 'show_typed_failure' },
    });
    const pending = pendingFailures.get(key);
    if (pending) {
      pending.repeats += 1;
      if (pending.repeats >= 3) { clearTimeout(pending.timer); pendingFailures.delete(key); send(); }
    } else {
      const timer = setTimeout(() => { pendingFailures.delete(key); send(); }, 30_000);
      pendingFailures.set(key, { timer, repeats: 1, send });
    }
  }).catch(() => reportActiveUIEvent({ level: 'debug', event: 'chat.image.failure_not_reported', surface: 'chat',
    conversation_id: context.conversationId, fields: { module: 'shell.transcript', cause: 'sha256_unavailable' } }));
}

function clearPending(context: ImagePresentationContext, objectDigest: string): void {
  const prefix = JSON.stringify([context.conversationId, objectDigest, context.source]).slice(0, -1) + ',';
  for (const [key, pending] of pendingFailures) {
    if (key.startsWith(prefix)) { clearTimeout(pending.timer); pendingFailures.delete(key); }
  }
}
