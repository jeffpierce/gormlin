import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAttemptSnapshot } from '../bridge/generated/dag.gen';
import { createJobsUsageReader, emptyJobsUsageReading, jobsUsageScopeKey } from './DAGJobsUsageReader';

const activeStates = new Set(['pending', 'ready', 'running', 'held']);

export function useDAGJobsUsage(client: HostClient, attempt: DAGAttemptSnapshot) {
  const [reading, setReading] = useState(emptyJobsUsageReading);
  const reader = useRef<ReturnType<typeof createJobsUsageReader>>();
  const conversationId = attempt.child.conversation_id;
  const since = attempt.created_at;
  const lifecycle = JSON.stringify([attempt.attempt_id, attempt.operation_id, attempt.state,
    attempt.results.map((result) => [result.result_id, result.receipt_id, result.source.operation_id, result.source.receipt_id])]);
  const active = activeStates.has(attempt.state);
  useEffect(() => {
    const next = createJobsUsageReader(client, setReading);
    reader.current = next;
    return () => { next.dispose(); if (reader.current === next) reader.current = undefined; };
  }, [client]);
  useEffect(() => { reader.current?.update({ conversationId, since, lifecycle, active }); }, [client, conversationId, since, lifecycle, active]);
  return reading.scope === jobsUsageScopeKey({ conversationId, since }) ? reading : emptyJobsUsageReading;
}
