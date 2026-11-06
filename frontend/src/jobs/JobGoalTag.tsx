import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobGoalChoice, JobRecord } from '../bridge/generated/jobs.gen';

const goalLabel = (goal: JobGoalChoice): string => goal.objective.length > 72 ? `${goal.objective.slice(0, 72)}…` : goal.objective || goal.goal_id;
const messageOf = (error: unknown): string => error instanceof Error ? error.message : typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : 'The goal request failed.';

export interface JobGoalTagProps {
  readonly client: HostClient | undefined;
  readonly job: JobRecord;
  readonly onNotice: (message: string | null) => void;
  readonly onError: (message: string | null) => void;
}

/** The operator's "Add to goal…" for one job. It lists the active goals, then
 * asks the host for the same tag the agent's goal_tag tool performs; the button
 * is disabled with its reason when the job has ended or no goal is active. */
export function JobGoalTag({ client, job, onNotice, onError }: JobGoalTagProps): ReactElement {
  const [choices, setChoices] = useState<readonly JobGoalChoice[] | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const jobKey = `${job.job_id}/${job.job_attempt_id}`;
  const keyRef = useRef(jobKey); keyRef.current = jobKey;
  const load = useCallback(async (): Promise<void> => {
    if (client === undefined) return;
    try { const reply = await client.jobsGoalChoices(); setChoices(reply.goals); } catch (cause: unknown) { setChoices(null); onError(`Active goals could not be read. ${messageOf(cause)}`); }
  }, [client, onError]);
  useEffect(() => { setOpen(false); void load(); }, [jobKey, load]);

  const ended = job.state === 'terminal';
  const reason = client === undefined ? 'The native host is unavailable.'
    : ended ? 'This job has ended; only a running job can be added to a goal.'
    : choices === null ? 'Reading active goals…'
    : choices.length === 0 ? 'No goal is active. Create or resume a goal first.' : null;

  const tag = async (goal: JobGoalChoice): Promise<void> => {
    if (client === undefined || busy) return;
    const started = jobKey; setBusy(true); setOpen(false); onError(null); onNotice(`Adding the job to "${goalLabel(goal)}"…`);
    try {
      const receipt = await client.jobsGoalTag({ job_id: job.job_id, goal_id: goal.goal_id, standing_agent_id: goal.standing_agent_id });
      if (keyRef.current === started) onNotice(`${receipt.outcome === 'tagged' ? 'Added to goal' : 'Already part of goal'} "${goalLabel(goal)}" (goal revision ${receipt.goal_revision}, ${receipt.job_kind}). ${receipt.effect}.`);
    } catch (cause: unknown) { if (keyRef.current === started) { onNotice(null); onError(messageOf(cause)); } } finally { setBusy(false); void load(); }
  };

  return <div className="jobs__goal-tag">
    <button type="button" className="jobs__goal-tag-button" disabled={reason !== null || busy} aria-expanded={open} title={reason ?? 'Make the goal wait for this job and continue on its result'} onClick={() => setOpen((value) => !value)}>Add to goal…</button>
    {reason !== null ? <span className="jobs__muted" role="note">{reason}</span> : null}
    {open && choices !== null ? <ul className="jobs__goal-tag-list" aria-label="Active goals">{choices.map((goal) => <li key={goal.goal_id}><button type="button" className="jobs__goal-tag-choice" onClick={() => void tag(goal)}>{goalLabel(goal)}</button></li>)}</ul> : null}
  </div>;
}
