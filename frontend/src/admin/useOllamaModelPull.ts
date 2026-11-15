import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { LocalModelOperation } from '../bridge/generated/onboardingLocal.gen';
import { adminErrorText } from './adminErrorText';
import { subscribePushedRead } from '../bridge/stateTopic';

export const pullFinished = (operation: LocalModelOperation | null): boolean => operation !== null && !['queued', 'running'].includes(operation.status);
const pendingPulls = new WeakMap<HostClient, string>();

/** The host owns each pull. Keep its caller command ID until its outcome is observed. */
export function useOllamaModelPull(client: HostClient, onSucceeded: () => void) {
  const [operation, setOperation] = useState<LocalModelOperation | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [tracking, setTracking] = useState(false);
  const alive = useRef(true);
  const active = useRef<string | null>(null);
  const generation = useRef(0);
  const readSequence = useRef(0);
  const stopRead = useRef<(() => void) | null>(null);
  const readNow = useRef<(() => Promise<void>) | null>(null);
  const accept = useRef<((observed: LocalModelOperation) => void) | null>(null);
  const onSucceededRef = useRef(onSucceeded); onSucceededRef.current = onSucceeded;
  useEffect(() => { alive.current = true; return () => { alive.current = false; generation.current += 1; stopRead.current?.(); }; }, []);

  const follow = useCallback((id: string, first?: LocalModelOperation) => {
    stopRead.current?.();
    const mine = ++generation.current;
    active.current = id; setTracking(true);
    const apply = (observed: LocalModelOperation) => {
      if (!alive.current || generation.current !== mine || observed.operation_id !== id) return;
      setOperation(observed); setError(null);
      if (pullFinished(observed)) {
        generation.current += 1;
        stopRead.current?.(); stopRead.current = null; readNow.current = null; accept.current = null;
        if (pendingPulls.get(client) === id) pendingPulls.delete(client);
        active.current = null; setTracking(false); setStarting(false);
        if (observed.status === 'succeeded') onSucceededRef.current();
      }
    };
    accept.current = apply;
    if (first?.operation_id === id) {
      apply(first);
      if (pullFinished(first)) return;
    }
    const read = async () => {
      const seq = ++readSequence.current;
      try {
        const reply = await client.readOnboardingLocalModels(id);
        if (!alive.current || generation.current !== mine || seq !== readSequence.current) return;
        if (!reply.operation || reply.operation.operation_id !== id) {
          setError('The host did not confirm this pull. Check its status again.'); return;
        }
        apply(reply.operation);
      } catch (cause) {
        if (alive.current && generation.current === mine && seq === readSequence.current)
          setError(`The pull outcome is unconfirmed: ${adminErrorText(cause, 'The host reply was unavailable.')} Check status again.`);
      }
    };
    readNow.current = read;
    stopRead.current = subscribePushedRead(client, 'onboarding.local', read, { scope: id, minGapMs: 500 });
  }, [client]);

  useEffect(() => {
    const id = pendingPulls.get(client);
    if (id) follow(id);
    return () => { stopRead.current?.(); };
  }, [client, follow]);

  const start = useCallback(async (model: string) => {
    if (active.current || pendingPulls.has(client)) return;
    const id = crypto.randomUUID();
    pendingPulls.set(client, id);
    active.current = id; setOperation(null); setError(null); setStarting(true); setTracking(true);
    try {
      const reply = await client.pullOnboardingLocalModel({ action: 'pull', command_id: id, model });
      if (alive.current && active.current === id) {
        if (reply.operation?.operation_id !== id) setError('The host did not confirm this pull. Check its status again.');
        follow(id, reply.operation?.operation_id === id ? reply.operation : undefined);
      }
    } catch (cause) {
      if (alive.current && active.current === id) {
        setError(`Pull of ${model} was not confirmed: ${adminErrorText(cause, 'The host reply was unavailable.')} Check status again.`);
        follow(id);
      }
    } finally { if (alive.current && active.current === id) setStarting(false); }
  }, [client, follow]);

  const cancel = useCallback(async () => {
    const id = active.current;
    if (!id || !operation || operation.operation_id !== id) return;
    readSequence.current += 1; setError(null);
    try {
      const reply = await client.cancelOnboardingLocalModel(id, crypto.randomUUID());
      if (alive.current && active.current === id && reply.operation?.operation_id === id) accept.current?.(reply.operation);
      else if (alive.current && active.current === id) setError('Cancel was not confirmed. Check status again.');
    } catch (cause) {
      if (alive.current && active.current === id) setError(`Cancel was not confirmed: ${adminErrorText(cause, 'The host reply was unavailable.')} Check status again.`);
    } finally {
      if (alive.current && active.current === id) void readNow.current?.();
    }
  }, [client, operation]);

  const check = useCallback(() => { void readNow.current?.(); }, []);
  return { operation, error, starting, tracking, start, cancel, check };
}
