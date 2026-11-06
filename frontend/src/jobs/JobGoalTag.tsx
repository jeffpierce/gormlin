import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobGoalChoice } from '../bridge/generated/jobs.gen';

const goalLabel = (goal: JobGoalChoice): string => goal.objective.length > 72 ? `${goal.objective.slice(0, 72)}…` : goal.objective || goal.goal_id;
const sentence = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1);
const messageOf = (error: unknown): string => error instanceof Error ? error.message : typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : 'The goal request failed.';

export interface JobGoalTagProps {
  readonly client: HostClient | undefined;
  /** The command job's job_id or the Jobs run's run_id; the host tells which. */
  readonly jobId: string;
  readonly running: boolean;
}

/** The operator's "Add to goal…" for one running job or Jobs run. It lists the
 * active goals, then asks the host for the same tag the agent's goal_tag tool
 * performs. The button is disabled with its reason when the job has ended or no
 * goal is active; the host's receipt or refusal shows beside it. */
export function JobGoalTag({ client, jobId, running }: JobGoalTagProps): ReactElement {
  const [choices, setChoices] = useState<readonly JobGoalChoice[] | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ readonly text: string; readonly failed: boolean } | null>(null);
  const jobRef = useRef(jobId); jobRef.current = jobId;
  const load = useCallback(async (): Promise<void> => {
    if (client === undefined) return;
    try { setChoices((await client.jobsGoalChoices()).goals); } catch (cause: unknown) { setChoices(null); setResult({ text: `Active goals could not be read. ${messageOf(cause)}`, failed: true }); }
  }, [client]);
  useEffect(() => { setOpen(false); setResult(null); void load(); }, [jobId, load]);

  const reason = client === undefined ? 'The native host is unavailable.'
    : !running ? 'This job has ended; only a running job can be added to a goal.'
    : choices === null ? 'Reading active goals…'
    : choices.length === 0 ? 'No goal is active. Create or resume a goal first.' : null;

  const tag = async (goal: JobGoalChoice): Promise<void> => {
    if (client === undefined || busy) return;
    const started = jobId; setBusy(true); setOpen(false); setResult({ text: `Adding the job to "${goalLabel(goal)}"…`, failed: false });
    try {
      const receipt = await client.jobsGoalTag({ job_id: jobId, goal_id: goal.goal_id, standing_agent_id: goal.standing_agent_id });
      if (jobRef.current === started) setResult({ text: `${receipt.outcome === 'tagged' ? 'Added to goal' : 'Already part of goal'} "${goalLabel(goal)}" (goal revision ${receipt.goal_revision}, ${receipt.job_kind}). ${sentence(receipt.effect)}.`, failed: false });
    } catch (cause: unknown) { if (jobRef.current === started) setResult({ text: messageOf(cause), failed: true }); } finally { setBusy(false); void load(); }
  };

  return <div className="jobs__goal-tag">
    <button type="button" className="jobs__goal-tag-button" disabled={reason !== null || busy} aria-expanded={open} title={reason ?? 'Make the goal wait for this job and continue on its result'} onClick={() => setOpen((value) => !value)}>Add to goal…</button>
    {reason !== null ? <span className="jobs__muted" role="note">{reason}</span> : null}
    {result !== null ? <span className={result.failed ? 'jobs__goal-tag-error' : 'jobs__muted'} role={result.failed ? 'alert' : 'status'}>{result.text}</span> : null}
    {open && choices !== null ? <ul className="jobs__goal-tag-list" aria-label="Active goals">{choices.map((goal) => <li key={goal.goal_id}><button type="button" className="jobs__goal-tag-choice" onClick={() => void tag(goal)}>{goalLabel(goal)}</button></li>)}</ul> : null}
  </div>;
}
