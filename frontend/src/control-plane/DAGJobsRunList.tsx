import { useMemo } from 'react';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import '../primitives/target-size/target-size.css';
import type { ControlPlane } from './useControlPlane';
import { FILTER_LABELS, ageText, count, dateText, indicator, runGroups, runStateLabel, summaryMatches, type RunFilter } from './DAGJobsShared';

export interface DAGJobsRunListProps {
  readonly plane: ControlPlane;
  readonly filter: RunFilter;
  readonly onFilter: (filter: RunFilter) => void;
  readonly knownRuns: readonly DAGRunSummary[];
}

/**
 * Literal Jobs run filters and list. Search and page coverage live in Admin.
 */
export function DAGJobsRunList({ plane, filter, onFilter, knownRuns }: DAGJobsRunListProps) {
  const snapshot = plane.snapshot;
  const runs = useMemo(() => (snapshot?.runs ?? []).filter((run) => summaryMatches(run, filter)), [snapshot, filter]);
  const groups = useMemo(() => runGroups(runs), [runs]);
  const filterCount = (kind: RunFilter) => (snapshot === undefined && knownRuns.length === 0 ? undefined : knownRuns.filter((run) => summaryMatches(run, kind)).length);
  return <aside className="dagJobs__runList" aria-label="Job run list">
    <div className="dagJobs__filters" role="toolbar" aria-label="Job filters">
      {(['all', 'active', 'holds', 'failed'] as const).map((kind) => <button type="button" className="target-size" data-filter={kind} key={kind} aria-pressed={filter === kind} onClick={() => onFilter(kind)}><span>{FILTER_LABELS[kind]}</span><span>{count(filterCount(kind))}</span></button>)}
    </div>
    {runs.length === 0 ? <p className="dagJobs__runListEmpty">{snapshot ? 'No runs match this filter.' : 'No job snapshot observed.'}</p> : groups.map((group) => <section key={group.label}><h3>{group.label}</h3>{group.rows.map((item) => <button type="button" key={item.run_id} className={item.run_id === plane.selectedRunId ? 'dagJobs__run--selected' : ''} aria-pressed={item.run_id === plane.selectedRunId} onClick={() => plane.selectRun(item.run_id)}><span className="dagJobs__runName"><StatusIndicator state={indicator(item.state)} showWord={false} /><span className="dagJobs__runTitleText" title={item.title || item.run_id}>{item.title || item.run_id}</span><b>{runStateLabel(item.state)}</b></span><span className="dagJobs__runMeta">{item.progress && item.progress.total > 0 ? <span className="dagJobs__runBar"><i style={{ width: `${Math.round((item.progress.completed / item.progress.total) * 100)}%` }} /></span> : <span className="dagJobs__runBar" aria-hidden="true" />}<small>{item.progress ? `${item.progress.completed}/${item.progress.total}` : 'no task counts'}</small><small title={dateText(item.created_at)}>{ageText(item.created_at)}</small></span></button>)}</section>)}
  </aside>;
}

export default DAGJobsRunList;
