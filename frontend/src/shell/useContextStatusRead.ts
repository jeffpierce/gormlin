import { useEffect, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import type { ContextStatusReply, ContextStatusRequest } from '../bridge/generated/contextStatus.gen';
import { typedErrorOf } from './transcriptModel';
import { transportDropCause } from '../bridge/transportDropCause';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { createPersistentFailureProbe } from '../diagnostic/persistentFailure';

interface StatusRead {
  readonly key: string;
  readonly status: ContextStatusReply | null;
  readonly loaded: boolean;
  readonly error: string | null;
  readonly reading: boolean;
  readonly retryOffered: boolean;
}

const targetKey = (target: ContextStatusRequest | null): string => target
  ? JSON.stringify([target.attachment_id, target.attachment_revision, target.conversation_id]) : '';

// Host errors are already redacted. Bound displayed text and keep arbitrary error
// messages out of diagnostics; a typed host code is safe to report there.
export function contextStatusCause(reason: unknown, fallback: string): string {
  const typed = typedErrorOf(reason);
  const raw = typed?.message || (reason instanceof Error ? reason.message : typeof reason === 'string' ? reason
    : typeof reason === 'object' && reason !== null && 'message' in reason && typeof reason.message === 'string' ? reason.message : '');
  const text = raw.replace(/\s+/g, ' ').trim();
  return text ? text.slice(0, 300) : fallback;
}

function causeCode(reason: unknown): string {
  const code = typedErrorOf(reason)?.code ?? '';
  return /^[a-z0-9_-]{1,80}$/i.test(code) ? code : 'context_status_read_failed';
}

// One attachment-qualified read lane serves both pushed refreshes and manual
// retries. A push while a request is running queues at most one further read.
export function useContextStatusRead(client: HostClient, target: ContextStatusRequest | null) {
  const [snapshot, setSnapshot] = useState<StatusRead>();
  const retryRef = useRef<{ key: string; run: () => void } | null>(null);
  const key = targetKey(target);

  useEffect(() => {
    if (target === null) return;
    const request = { ...target };
    const requestKey = targetKey(request);
    // One record per attachment once the same host refusal has persisted; a drop is recorded
    // by the reconnect instead (diagnostic/persistentFailure.ts).
    const failure = createPersistentFailureProbe({ event: 'context_status.read_failed', surface: 'chat',
      conversation_id: request.conversation_id, report: reportActiveUIEvent,
      fields: { attachment_id: request.attachment_id, attachment_revision: request.attachment_revision,
        effect: 'status_unavailable_or_stale' } });
    let disposed = false, running = false, again = false;
    const run = async (): Promise<void> => {
      if (running) { again = true; return; }
      running = true;
      do {
        again = false;
        setSnapshot((previous) => previous?.key === requestKey ? { ...previous, reading: true }
          : { key: requestKey, status: null, loaded: false, error: null, reading: true, retryOffered: false });
        try {
          const status = await client.readContextStatus(request);
          if (disposed) break;
          setSnapshot((previous) => ({ key: requestKey, status, loaded: true, error: null, reading: false,
            retryOffered: previous?.key === requestKey && previous.retryOffered }));
          if (failure.ok()) {
            void client.uiEvent({ level: 'info', event: 'context_status.read_recovered', surface: 'chat',
              conversation_id: request.conversation_id, fields: { attachment_id: request.attachment_id,
                attachment_revision: request.attachment_revision } }).catch(() => undefined);
          }
        } catch (reason) {
          if (disposed) break;
          const error = contextStatusCause(reason, 'The host did not provide a cause.');
          setSnapshot((previous) => ({ key: requestKey, status: previous?.key === requestKey ? previous.status : null,
            loaded: previous?.key === requestKey && previous.loaded, error, reading: false, retryOffered: true }));
          if (transportDropCause(reason) === null) failure.fail(causeCode(reason));
        }
      } while (again && !disposed);
      running = false;
    };
    const retry = () => { void run(); };
    retryRef.current = { key: requestKey, run: retry };
    const stop = subscribePushedRead(client, 'conversation.activity', run,
      { scope: request.conversation_id, minGapMs: 1000 });
    return () => { disposed = true; stop(); if (retryRef.current?.run === retry) retryRef.current = null; };
  }, [client, target?.attachment_id, target?.attachment_revision, target?.conversation_id]);

  const current = snapshot?.key === key ? snapshot : undefined;
  const retry = () => { if (retryRef.current?.key === key && !current?.reading) retryRef.current.run(); };
  return { status: current?.status ?? null, loaded: current?.loaded ?? false, error: current?.error ?? null,
    reading: current?.reading ?? false, retryOffered: current?.retryOffered ?? false, retry };
}
