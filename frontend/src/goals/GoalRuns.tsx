import type { GoalRunRef } from '../bridge/generated/goals.gen';
import './GoalSummary.css';

const label = (run: GoalRunRef): string => run.title || run.run_id;

/** Every job of the goal, newest first: its Jobs runs (each opening that run when onOpenRun is given) and its command jobs. A job added to the goal while it ran says so. The host lists at most 20; runsMore says older ones were left out. */
export function GoalRuns({ runs, runsMore, onOpenRun }: { readonly runs: readonly GoalRunRef[]; readonly runsMore: boolean; readonly onOpenRun?: (runId: string) => void }) {
  if (runs.length === 0) return null;
  return <section className="goalRuns" aria-label="Jobs for this goal">
    <h4 className="goalRuns__title">Jobs</h4>
    <ul className="goalRuns__list">
      {runs.map((run) => <li key={run.run_id} className="goalRuns__item" data-kind={run.kind || 'dag'}>
        {run.kind !== 'command' && onOpenRun
          ? <button type="button" className="goalRuns__link" onClick={() => onOpenRun(run.run_id)} aria-label={`Open job ${label(run)}, ${run.state}${run.tagged ? ', added to the goal' : ''}`}>{label(run)}</button>
          : <span className="goalRuns__name" title={run.run_id}>{run.kind === 'command' ? 'Command: ' : ''}{label(run)}</span>}
        <span className="goalRuns__state" data-state={run.state}>{run.tagged ? <span className="goalRuns__tag">added · </span> : null}{run.state}</span>
      </li>)}
    </ul>
    {runsMore && <p className="goalRuns__more">Showing the newest {runs.length} jobs; older ones are in Jobs.</p>}
  </section>;
}
