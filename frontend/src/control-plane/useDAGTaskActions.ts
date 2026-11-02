import { useCallback, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGMutation, DAGTaskCommand } from '../bridge/generated/dag.gen';

const definitiveCodes = new Set(['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-BINDING-MISSING', 'ERR-BINDING-AMBIGUOUS', 'ERR-MODEL-SELECTION-HOLD', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-COMMIT-CONFLICT', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-AGENT-DISABLED', 'ERR-AGENT-UNAVAILABLE']);
const text = (cause: unknown): string => {
  if (cause instanceof Error && cause.message) return cause.message;
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string') return cause.message;
  return 'The task control reply was unavailable.';
};
const code = (cause: unknown): string | undefined => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : undefined;

export interface DAGTaskActions {
  readonly pending: boolean;
  readonly unanswered: boolean;
  readonly receipt: DAGMutation | null;
  readonly error: string | null;
  readonly scope: Pick<DAGTaskCommand, 'run_id' | 'task_id'> | null;
  readonly issue: (command: DAGTaskCommand) => Promise<void>;
  readonly recover: () => Promise<void>;
}

export function useDAGTaskActions(client: HostClient, refresh: () => Promise<void>): DAGTaskActions {
  const commandRef = useRef<DAGTaskCommand | null>(null);
  const running = useRef(false);
  const [pending, setPending] = useState(false);
  const [unanswered, setUnanswered] = useState(false);
  const [receipt, setReceipt] = useState<DAGMutation | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [scope, setScope] = useState<Pick<DAGTaskCommand, 'run_id' | 'task_id'> | null>(null);
  const issue = useCallback(async (command: DAGTaskCommand) => {
    if (running.current || (commandRef.current !== null && commandRef.current !== command)) return;
    setScope({ run_id: command.run_id, task_id: command.task_id });
    running.current = true; commandRef.current = command; setPending(true); setUnanswered(false); setReceipt(null); setError(null);
    let settled = false;
    try { const result = await client.controlDAG(command); setReceipt(result); commandRef.current = null; setPending(false); settled = true; }
    catch (cause) { setError(text(cause)); setPending(false); if (definitiveCodes.has(code(cause) ?? '')) { commandRef.current = null; setUnanswered(false); } else setUnanswered(true); }
    finally { running.current = false; }
    if (settled) { try { await refresh(); } catch (cause) { setError(text(cause)); } }
  }, [client, refresh]);
  const recover = useCallback(async () => { const command = commandRef.current; if (!command || running.current) return; await issue(command); }, [issue]);
  return { pending, unanswered, receipt, error, scope, issue, recover };
}
