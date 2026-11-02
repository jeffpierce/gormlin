import type { GoalRunRef } from '../bridge/generated/goals.gen';
import './GoalSummary.css';

/** Every Jobs run recorded for the goal, newest first, each opening that run. The host lists at most 20; runsMore says older ones were left out. */
export function GoalRuns({ runs, runsMore, onOpenRun }: { readonly runs: readonly GoalRunRef[]; readonly runsMore: boolean; readonly onOpenRun: (runId: string) => void }) {
  if (runs.length === 0) return null;
  return <section className="goalRuns" aria-label="Jobs for this goal">
    <h4 className="goalRuns__title">Jobs</h4>
    <ul className="goalRuns__list">
      {runs.map((run) => <li key={run.run_id} className="goalRuns__item">
        <button type="button" className="goalRuns__link" onClick={() => onOpenRun(run.run_id)} aria-label={`Open job ${run.title || run.run_id}, ${run.state}`}>{run.title || run.run_id}</button>
        <span className="goalRuns__state" data-state={run.state}>{run.state}</span>
      </li>)}
    </ul>
    {runsMore && <p className="goalRuns__more">Showing the newest {runs.length} jobs; older ones are in Jobs.</p>}
  </section>;
}
