import { useCallback, useEffect, useRef, useState, useSyncExternalStore, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobGoalChoice } from '../bridge/generated/jobs.gen';
import { findGoalTagHold, finishGoalTag, goalTagCapacity, goalTagDefinitelyRefused, readGoalTagHolds, reserveGoalTag, subscribeGoalTagHolds } from './goalTagSession';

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
  const holds = useSyncExternalStore((notify) => subscribeGoalTagHolds(client, notify), () => readGoalTagHolds(client), () => readGoalTagHolds(client));
  const principal = client?.lastReady()?.endpoint?.principal_id ?? '';
  const host = client?.lastReady()?.endpoint?.host_id ?? '';
  const held = findGoalTagHold(holds, principal, host, jobId);
  const scopeRef = useRef({ client, principal, host, jobId }); scopeRef.current = { client, principal, host, jobId };
  const inFlight = useRef<symbol | null>(null);
  const load = useCallback(async (): Promise<void> => {
    if (client === undefined) return;
    const scope = scopeRef.current;
    const current = () => scopeRef.current.client === scope.client && scopeRef.current.principal === scope.principal && scopeRef.current.host === scope.host && scopeRef.current.jobId === scope.jobId && client.lastReady()?.endpoint?.principal_id === scope.principal && client.lastReady()?.endpoint?.host_id === scope.host;
    try { const choices = (await client.jobsGoalChoices()).goals; if (current()) setChoices(choices); } catch (cause: unknown) { if (current()) { setChoices(null); setResult({ text: `Active goals could not be read. ${messageOf(cause)}`, failed: true }); } }
  }, [client]);
  useEffect(() => { inFlight.current = null; setBusy(false); setOpen(false); setResult(null); setChoices(null); void load(); }, [jobId, principal, host, load]);

  const reason = client === undefined ? 'The native host is unavailable.'
    : !principal || !host ? 'The current host identity is unavailable; the goal tag cannot be sent.'
    : held ? held.message
    : holds.holds.size >= goalTagCapacity ? 'Too many goal tags are awaiting a confirmed result. Resolve those before sending another.'
    : !running ? 'This job has ended; only a running job can be added to a goal.'
    : choices === null ? 'Reading active goals…'
    : choices.length === 0 ? 'No goal is active. Create or resume a goal first.' : null;

  const tag = async (goal: JobGoalChoice): Promise<void> => {
    if (client === undefined || busy) return;
    const requestPrincipal = client.lastReady()?.endpoint?.principal_id ?? '';
    const requestHost = client.lastReady()?.endpoint?.host_id ?? '';
    if (requestPrincipal !== principal || requestHost !== host) { setResult({ text: 'The host identity changed. Refresh active goals before tagging.', failed: true }); return; }
    const hold = reserveGoalTag(client, requestPrincipal, requestHost, jobId, goal.goal_id);
    if (!hold) { setResult({ text: 'The goal tag could not be reserved. Check the current host and unresolved goal tags before trying again.', failed: true }); return; }
    inFlight.current = hold.token;
    const sameScope = () => scopeRef.current.client === client && scopeRef.current.principal === requestPrincipal && scopeRef.current.host === requestHost && scopeRef.current.jobId === hold.jobId && client.lastReady()?.endpoint?.principal_id === requestPrincipal && client.lastReady()?.endpoint?.host_id === requestHost;
    setBusy(true); setOpen(false); setResult({ text: `Adding the job to "${goalLabel(goal)}"…`, failed: false });
    try {
      const receipt = await client.jobsGoalTag({ job_id: jobId, goal_id: goal.goal_id, standing_agent_id: goal.standing_agent_id });
      finishGoalTag(client, hold);
      if (sameScope()) setResult({ text: `${receipt.outcome === 'tagged' ? 'Added to goal' : 'Already part of goal'} “${goalLabel(goal)}” (goal revision ${receipt.goal_revision}, ${receipt.job_kind}). ${sentence(receipt.effect)}.`, failed: false });
    } catch (cause: unknown) {
      if (goalTagDefinitelyRefused(cause)) { finishGoalTag(client, hold); if (sameScope()) setResult({ text: messageOf(cause), failed: true }); }
      else { finishGoalTag(client, hold, `The goal tag for job ${hold.jobId} and goal ${hold.goalId} could not be confirmed. Check the job and goal before trying another tag. ${messageOf(cause)}`); if (sameScope()) setResult(null); }
    } finally { if (inFlight.current === hold.token) { inFlight.current = null; if (sameScope()) { setBusy(false); void load(); } } }
  };

  return <div className="jobs__goal-tag">
    <button type="button" className="jobs__goal-tag-button" disabled={reason !== null || busy} aria-expanded={open} title={reason ?? 'Make the goal wait for this job and continue on its result'} onClick={() => setOpen((value) => !value)}>Add to goal…</button>
    {reason !== null ? <span className={held?.status === 'unconfirmed' ? 'jobs__goal-tag-error' : 'jobs__muted'} role={held?.status === 'unconfirmed' ? 'alert' : 'note'}>{reason}</span> : null}
    {result !== null ? <span className={result.failed ? 'jobs__goal-tag-error' : 'jobs__muted'} role={result.failed ? 'alert' : 'status'}>{result.text}</span> : null}
    {open && reason === null && !busy && choices !== null ? <ul className="jobs__goal-tag-list" aria-label="Active goals">{choices.map((goal) => <li key={goal.goal_id}><button type="button" className="jobs__goal-tag-choice" onClick={() => void tag(goal)}>{goalLabel(goal)}</button></li>)}</ul> : null}
  </div>;
}
