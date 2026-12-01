import { sendActiveUIEvent, reportActiveUIEvent } from '../diagnostic/uiEvent';

export type ImagePresentationSource = 'child_result' | 'generated' | 'tool';
export interface ImagePresentationContext { readonly conversationId?: string; readonly source: ImagePresentationSource }

interface PendingFailure { event: Parameters<typeof reportActiveUIEvent>[0]; timer?: ReturnType<typeof setTimeout>; repeats: number; sending: boolean }
const reported = new Set<string>();
const pendingFailures = new Map<string, PendingFailure>();

export async function imageURIHash(uri: string): Promise<string> {
  const objectDigest = uri.match(/^gormlin-objects:\/\/sha256\/[0-9a-f]{2}\/[0-9a-f]{2}\/([0-9a-f]{64})$/)?.[1];
  if (objectDigest) return objectDigest;
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) throw new Error('sha256_unavailable');
  const hash = await subtle.digest('SHA-256', new TextEncoder().encode(uri));
  return [...new Uint8Array(hash)].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

export function reportImageUnavailable(context: ImagePresentationContext, uri: string, size: number | null, cause: string): void {
  void imageURIHash(uri).then((objectDigest) => {
    const key = JSON.stringify([context.conversationId, objectDigest, context.source, cause]);
    if (reported.has(key)) return;
    let pending = pendingFailures.get(key);
    if (!pending) {
      pending = { event: { level: 'warn', event: 'chat.image.not_presented', surface: 'chat', conversation_id: context.conversationId, cause,
        fields: { module: 'shell.transcript', object_digest: objectDigest, size_bytes: size, source: context.source, decision: 'show_typed_failure' } }, repeats: 0, sending: false };
      pendingFailures.set(key, pending);
    }
    pending.repeats++;
    if (deterministicFailure(cause)) {
      void sendFailure(key, pending);
    } else if (pending.repeats >= 3) {
      if (pending.timer !== undefined) clearTimeout(pending.timer);
      pending.timer = undefined;
      void sendFailure(key, pending);
    } else if (pending.timer === undefined) {
      pending.timer = setTimeout(() => { pending!.timer = undefined; void sendFailure(key, pending!); }, 30_000);
    }
  }).catch(() => reportActiveUIEvent({ level: 'debug', event: 'chat.image.failure_not_reported', surface: 'chat',
    conversation_id: context.conversationId, fields: { module: 'shell.transcript', cause: 'sha256_unavailable' } }));
}

function deterministicFailure(cause: string): boolean {
  return /reference was invalid|reference was unsupported|type was unsupported|size was unavailable|digest did not match|could not be decoded|could not be loaded \((404|410)\)/i.test(cause);
}

async function sendFailure(key: string, pending: PendingFailure): Promise<void> {
  if (pending.sending || !pendingFailures.has(key)) return;
  pending.sending = true;
  try {
    const ack = await sendActiveUIEvent(pending.event) as { host_note_queued?: unknown };
    if (ack?.host_note_queued === 'queued' || ack?.host_note_queued === 'already') {
      if (pendingFailures.get(key) === pending) pendingFailures.delete(key);
      if (pending.timer !== undefined) clearTimeout(pending.timer);
      if (reported.size >= 512) reported.delete(reported.values().next().value!);
      reported.add(key);
    }
  } catch {
    // Keep the report retryable when the conversation is closed or the host is unavailable.
  } finally {
    pending.sending = false;
  }
}

export function flushPendingImageFailures(conversationId?: string): void {
  for (const [key, pending] of pendingFailures) {
    if (conversationId === undefined || pending.event.conversation_id === conversationId) void sendFailure(key, pending);
  }
}

if (typeof window !== 'undefined') window.addEventListener('pagehide', () => flushPendingImageFailures());
