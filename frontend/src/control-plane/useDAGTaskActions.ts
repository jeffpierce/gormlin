import { useCallback, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGMutation, DAGTaskCommand } from '../bridge/generated/dag.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const text = (cause: unknown): string => {
  if (cause instanceof Error && cause.message) return cause.message;
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string') return cause.message;
  return 'That did not go through.';
};

export interface DAGTaskActions {
  readonly pending: boolean;
  readonly receipt: DAGMutation | null;
  readonly error: string | null;
  readonly scope: Pick<DAGTaskCommand, 'run_id' | 'task_id'> | null;
  readonly issue: (command: DAGTaskCommand) => Promise<void>;
}

/** Task controls go out the moment they are pressed, however many are already in flight. A control that failed, or
 * whose reply never came, locks nothing: the person sees why once and every control stays available; what the
 * earlier one did is seen in the task itself. pending only says that one is waiting for its reply. */
export function useDAGTaskActions(client: HostClient, refresh: () => Promise<void>): DAGTaskActions {
  const [inFlight, setInFlight] = useState(0);
  const [receipt, setReceipt] = useState<DAGMutation | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [scope, setScope] = useState<Pick<DAGTaskCommand, 'run_id' | 'task_id'> | null>(null);
  const issue = useCallback(async (command: DAGTaskCommand) => {
    setScope({ run_id: command.run_id, task_id: command.task_id });
    setInFlight((count) => count + 1); setReceipt(null); setError(null);
    let settled = false;
    try { const result = await client.controlDAG(command); setReceipt(result); settled = true; }
    catch (cause) {
      setError(text(cause));
      reportActiveUIEvent({ level: 'warn', event: 'jobs.task_control.failed', surface: 'jobs', cause: text(cause),
        fields: { run_id: command.run_id, task_id: command.task_id, command_id: command.command_id } });
    }
    finally { setInFlight((count) => count - 1); }
    // The control went through; a failed read after it is the host's own, logged and read again on the next push.
    if (settled) { try { await refresh(); } catch (cause) { reportActiveUIEvent({ level: 'warn', event: 'jobs.task_control.read_failed', surface: 'jobs', cause: text(cause), fields: { run_id: command.run_id } }); } }
  }, [client, refresh]);
  return { pending: inFlight > 0, receipt, error, scope, issue };
}
