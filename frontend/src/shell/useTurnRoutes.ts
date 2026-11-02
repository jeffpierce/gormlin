import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { TurnRoute } from '../bridge/generated/turnRoute.gen';
import type { TranscriptMessage } from './Transcript';

/**
 * Which account/payer and model answered each shown assistant turn, read from
 * the usage attempts recorded at admission. It re-reads when the set of shown
 * turns changes, and once more when a shown turn has no record yet (a turn
 * still being admitted). A failed read leaves turns unlabeled and logs nothing
 * to the page: the label is evidence, never a guess.
 */
export function useTurnRoutes(client: HostClient, conversationId: string | undefined,
  messages: ReadonlyArray<TranscriptMessage<unknown>>): ReadonlyMap<string, TurnRoute> {
  const operations = useMemo(() => {
    const ids: string[] = [];
    const seen = new Set<string>();
    for (const message of messages) {
      const id = message.chronology?.operationId;
      if (message.role !== 'assistant' || !id || seen.has(id) || message.chronology?.groupId.startsWith('notice:')) continue;
      seen.add(id);
      ids.push(id);
    }
    return ids;
  }, [messages]);
  const key = `${conversationId ?? ''}|${operations.join(',')}`;
  const [routes, setRoutes] = useState<ReadonlyMap<string, TurnRoute>>(new Map());
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!conversationId || operations.length === 0) { setRoutes(new Map()); return; }
    let alive = true;
    client.readTurnRoutes(conversationId, operations).then((turns) => {
      if (!alive) return;
      setRoutes(new Map(turns.map((turn) => [turn.operation_id, turn])));
      const latest = turns.find((turn) => turn.operation_id === operations[operations.length - 1]);
      // A subscription turn's allowance arrives with its first usage snapshot, which can land just after this read.
      const missingLatest = !latest || (latest.intended_class.includes('subscription') && !latest.allowance);
      if (missingLatest && attempt < 3) setTimeout(() => { if (alive) setAttempt((value) => value + 1); }, 4000);
    }).catch(() => { if (alive) setRoutes(new Map()); });
    return () => { alive = false; };
    // key captures conversation and shown operations; attempt re-reads a turn still being admitted.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, key, attempt]);
  useEffect(() => { setAttempt(0); }, [key]);
  return routes;
}
