import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGTaskAction, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { adminErrorText } from '../admin/adminErrorText';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { orderRowMenu } from '../primitives/menu/rowMenuTypes';
import { copyFromRowMenu } from '../control-plane/rowMenuActions';
import { controlDispositionText } from '../control-plane/controlDisposition';
import { reviewHoldMenu } from './holdRowMenu';

const verbs: Readonly<Record<string, string>> = { accept_anyway: 'Accept anyway', cancel_task: 'Cancel task' };
const done: Readonly<Record<string, string>> = { accept_anyway: 'Accepted anyway; dependents may now start.', retry_at: 'Retry ordered; the reviewer will judge the new attempt.', cancel_task: 'Task cancelled with its unstarted dependents.' };

/** The host's hold record for a task a reviewer's verdict holds, with the three rulings on it. A ruling goes out the
 * moment it is pressed and names the run and task only: the host rules on the task's current hold. */
export function ReviewHoldPanel({ client, runId, task, className, surface = 'jobs' }: { readonly client: HostClient; readonly runId: string; readonly task: DAGTaskSnapshot; readonly className: string; readonly surface?: 'board' | 'jobs' }) {
  const hold = task.review_hold;
  const [choice, setChoice] = useState('');
  const [message, setMessage] = useState<{ readonly text: string; readonly failed: boolean } | null>(null);
  const retryChoice = hold?.retry_choices.some((item) => item.id === choice) ? choice : hold?.retry_choices[0]?.id;
  const rule = async (action: DAGTaskAction, at = retryChoice) => {
    setMessage(null);
    try {
      const reply = await client.controlDAG({ command_id: crypto.randomUUID(), action, run_id: runId, task_id: task.task_id, ...(action === 'retry_at' ? { retry_choice: at } : {}) });
      // A repeat (already over, already ruled) is a success said in its own words, not the first ruling's.
      const summary = reply.disposition === 'retry_queued' && at === 'rerun'
        ? 'Reviewer rerun queued.'
        : done[action] ?? 'Done.';
      setMessage({ text: reply.disposition.startsWith('already_') ? controlDispositionText(reply.disposition) : summary, failed: false });
    } catch (cause) { setMessage({ text: adminErrorText(cause, 'The ruling was not accepted.'), failed: true }); }
  };
  // The menu offers the rulings the host lists (one Retry per offered level), through the same rule().
  const menu = useRowMenu({ surface, kind: 'review_hold', state: task.state, id: task.task_id, label: `Review hold actions for ${task.spec.title || task.spec.key}` },
    orderRowMenu(reviewHoldMenu(task)).map((item) => ({ ...item, run: item.key === 'copy_task_id' ? () => copyFromRowMenu(task.task_id, 'task ID', surface)
      : item.key.startsWith('retry_at:') ? () => { const at = item.key.slice('retry_at:'.length); setChoice(at); void rule('retry_at', at); }
        : () => { void rule(item.key as DAGTaskAction); } })));
  if (!hold) return null;
  return <section className={className} aria-label={`Review hold on ${task.spec.title || task.spec.key}`} {...menu.rowProps}>
    <p><RowMenuName menu={menu} label={`Actions for ${task.spec.title || task.spec.key}`}><strong>{task.spec.title || task.spec.key}</strong></RowMenuName> · {hold.summary}</p>
    <div>
      {hold.actions.includes('accept_anyway') && <button type="button" onClick={() => { void rule('accept_anyway'); }}>{verbs.accept_anyway}</button>}
      {hold.actions.includes('retry_at') && <>
        <label>Retry at <select value={retryChoice} onChange={(event) => setChoice(event.target.value)}>{hold.retry_choices.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}</select></label>
        <button type="button" onClick={() => { void rule('retry_at'); }}>Retry</button></>}
      {hold.actions.includes('cancel_task') && <button type="button" onClick={() => { void rule('cancel_task'); }}>{verbs.cancel_task}</button>}
    </div>
    {message && <p role={message.failed ? 'alert' : 'status'}>{message.text}</p>}
    {menu.element}
  </section>;
}
