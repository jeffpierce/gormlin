import { useEffect } from 'react';
import type { DAGRunSummariesPage } from '../bridge/generated/dag.gen';
import type { DAGJobsRunListObservation } from './useDAGJobsRunListObservation';
import { runStateLabel } from './DAGJobsShared';

interface RunListProps {
  readonly snapshot?: DAGRunSummariesPage;
  readonly observation?: DAGJobsRunListObservation;
  readonly before?: number;
  readonly beforeRunId?: string;
  readonly selected: string;
  readonly disabled: boolean;
  readonly onSelect: (run: string) => void;
}

/** Draw the observed Admin page immediately. Search also covers pages seen earlier in Admin or Jobs. */
export function DAGJobsRunListObservationView({ snapshot, observation, before, beforeRunId, selected, disabled, onSelect }: RunListProps) {
  const observePage = observation?.observePage;
  useEffect(() => { if (snapshot) observePage?.(snapshot, before, beforeRunId); }, [snapshot, before, beforeRunId, observePage]);
  const searching = Boolean(observation?.search.trim());
  const rows = searching ? observation?.matches ?? [] : snapshot?.runs ?? [];
  return <section className="dagJobs__adminRunSearch" aria-label="Loaded job runs">
    {observation && <label className="dagJobs__search">Search<input type="search" value={observation.search} onChange={(event) => observation.setSearch(event.target.value)} placeholder="Run title or ID" aria-label="Search loaded runs by title or ID" /></label>}
    {rows.length === 0 ? snapshot && <p>{searching ? 'No loaded runs match this search.' : 'No job runs on this page.'}</p>
      : <ul>{rows.map((run) => <li key={run.run_id}><button type="button" disabled={disabled} aria-current={run.run_id === selected ? 'true' : undefined} onClick={() => onSelect(run.run_id)}>
        {run.title || 'Untitled run'} · {runStateLabel(run.state)}{run.progress && ` · ${run.progress.completed}/${run.progress.total} completed`}
      </button></li>)}</ul>}
  </section>;
}
