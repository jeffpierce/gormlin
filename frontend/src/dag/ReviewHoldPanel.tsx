import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGTaskAction, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { adminErrorText } from '../admin/adminErrorText';

const verbs: Readonly<Record<string, string>> = { accept_anyway: 'Accept anyway', cancel_task: 'Cancel task' };
const done: Readonly<Record<string, string>> = { accept_anyway: 'Accepted anyway; dependents may now start.', retry_at: 'Retry ordered; the reviewer will judge the new attempt.', cancel_task: 'Task cancelled with its unstarted dependents.' };

/** The host's hold record for a task a reviewer's verdict holds, with the three rulings on it. */
export function ReviewHoldPanel({ client, runId, task, className }: { readonly client: HostClient; readonly runId: string; readonly task: DAGTaskSnapshot; readonly className: string }) {
  const hold = task.review_hold;
  const [choice, setChoice] = useState('');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ readonly text: string; readonly failed: boolean } | null>(null);
  if (!hold) return null;
  const retryChoice = hold.retry_choices.some((item) => item.id === choice) ? choice : hold.retry_choices[0]?.id;
  const rule = async (action: DAGTaskAction) => {
    if (busy || !task.current_attempt_id) return;
    setBusy(true); setMessage(null);
    try {
      await client.controlDAG({ command_id: crypto.randomUUID(), action, run_id: runId, task_id: task.task_id, expected_attempt_id: task.current_attempt_id, ...(action === 'retry_at' ? { retry_choice: retryChoice } : {}) });
      setMessage({ text: done[action] ?? 'Done.', failed: false });
    } catch (cause) { setMessage({ text: adminErrorText(cause, 'The ruling was not accepted.'), failed: true }); }
    finally { setBusy(false); }
  };
  return <section className={className} aria-label={`Review hold on ${task.spec.title || task.spec.key}`}>
    <p><strong>{task.spec.title || task.spec.key}</strong> · {hold.summary}</p>
    <div>
      {hold.actions.includes('accept_anyway') && <button type="button" disabled={busy} onClick={() => { void rule('accept_anyway'); }}>{verbs.accept_anyway}</button>}
      {hold.actions.includes('retry_at') && <>
        <label>Retry at <select value={retryChoice} disabled={busy} onChange={(event) => setChoice(event.target.value)}>{hold.retry_choices.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}</select></label>
        <button type="button" disabled={busy} onClick={() => { void rule('retry_at'); }}>Retry</button></>}
      {hold.actions.includes('cancel_task') && <button type="button" disabled={busy} onClick={() => { void rule('cancel_task'); }}>{verbs.cancel_task}</button>}
    </div>
    {message && <p role={message.failed ? 'alert' : 'status'}>{message.text}</p>}
  </section>;
}
