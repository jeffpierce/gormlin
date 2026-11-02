import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { LocalModelOperation } from '../bridge/generated/onboardingLocal.gen';
import { adminErrorText } from './adminErrorText';

const POLL_MS = 1000;
export const pullFinished = (operation: LocalModelOperation | null): boolean => operation !== null && !['queued', 'running'].includes(operation.status);

/**
 * One in-app Ollama model pull (the host's onboarding.local-models pull
 * command). The host owns the download; this only starts it, reads its state
 * once a second until it ends, and asks the host to cancel. A failed read stops
 * the loop and says so; it is never retried silently, and the pull keeps running
 * on the host.
 */
export function useOllamaModelPull(client: HostClient, onSucceeded: () => void) {
  const [operation, setOperation] = useState<LocalModelOperation | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const alive = useRef(true);
  const loop = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; loop.current += 1; }; }, []);

  const follow = useCallback(async (first: LocalModelOperation) => {
    const mine = ++loop.current;
    let current = first;
    setOperation(current);
    while (alive.current && loop.current === mine && !pullFinished(current)) {
      await new Promise((resolve) => setTimeout(resolve, POLL_MS));
      if (!alive.current || loop.current !== mine) return;
      try {
        const reply = await client.readOnboardingLocalModels(current.operation_id);
        if (!reply.operation) { setError('The host no longer reports this pull. Check the model list.'); return; }
        current = reply.operation; setOperation(current);
      } catch (cause) { setError(`The pull's progress could not be read: ${adminErrorText(cause, 'The host reply was unavailable.')} The pull keeps running on the host; refresh the model list to see the result.`); return; }
    }
    if (alive.current && loop.current === mine && current.status === 'succeeded') onSucceeded();
  }, [client, onSucceeded]);

  const start = useCallback(async (model: string) => {
    setError(null); setStarting(true);
    try {
      const reply = await client.pullOnboardingLocalModel({ action: 'pull', command_id: crypto.randomUUID(), model });
      if (alive.current && reply.operation) void follow(reply.operation);
    } catch (cause) { if (alive.current) setError(`Pull of ${model} was not started: ${adminErrorText(cause, 'The host reply was unavailable.')}`); }
    finally { if (alive.current) setStarting(false); }
  }, [client, follow]);

  const cancel = useCallback(async () => {
    if (!operation) return;
    setError(null);
    try {
      const reply = await client.cancelOnboardingLocalModel(operation.operation_id, crypto.randomUUID());
      if (alive.current && reply.operation) setOperation(reply.operation);
    } catch (cause) { if (alive.current) setError(`Cancel was not confirmed: ${adminErrorText(cause, 'The host reply was unavailable.')}`); }
  }, [client, operation]);

  return { operation, error, starting, start, cancel };
}
