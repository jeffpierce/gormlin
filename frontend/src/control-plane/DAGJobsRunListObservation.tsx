import type { ControlPlane } from './useControlPlane';
import type { DAGJobsRunListObservation } from './useDAGJobsRunListObservation';
import { runStateLabel } from './DAGJobsShared';

/** Existing Jobs search, page metadata, paging, and loaded-page matches in Admin's Job runs disclosure. */
export function DAGJobsRunListObservationView({ plane, observation }: { readonly plane: ControlPlane; readonly observation: DAGJobsRunListObservation }) {
  const snapshot = plane.snapshot;
  return <section className="dagJobs__adminRunSearch" aria-label="Loaded job runs">
    <label className="dagJobs__search">Search<input type="search" value={observation.search} onChange={(event) => observation.setSearch(event.target.value)} placeholder="Run title or ID" aria-label="Search runs by title or ID" /></label>
    <div className="dagJobs__listHeader"><strong>Runs</strong></div>
    {observation.matches.length === 0 ? snapshot && <p>{snapshot.runs.length === 0 ? 'No runs yet.' : 'No runs match this search.'}</p> : <ul>{observation.matches.map((run) => <li key={run.run_id}><button type="button" aria-current={run.run_id === plane.selectedRunId ? 'true' : undefined} onClick={() => plane.selectRun(run.run_id)}>{run.title || 'Untitled run'} · {runStateLabel(run.state)}</button></li>)}</ul>}
    <div className="dagJobs__page"><button type="button" disabled={!snapshot?.has_more || plane.loading} onClick={() => plane.changePage(snapshot?.next_before_sequence)}>Older</button><button type="button" disabled={plane.loading || plane.beforeSequence === undefined} onClick={() => plane.changePage(undefined)}>Newest</button></div>
  </section>;
}
