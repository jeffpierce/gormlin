import { useMemo } from 'react';
import '../primitives/target-size/target-size.css';
import type { ControlPlane } from './useControlPlane';
import { FILTER_LABELS, ageText, count, dateText, runGroups, runStateLabel, stateTone, summaryMatches, type RunFilter } from './DAGJobsShared';

export interface DAGJobsRunListProps {
  readonly plane: ControlPlane;
  readonly filter: RunFilter;
  readonly onFilter: (filter: RunFilter) => void;
}

/**
 * Literal Jobs run filters and list. Counts cover the runs read so far and carry a plus while the host
 * has more; Newer and Older page through the host's run list.
 */
export function DAGJobsRunList({ plane, filter, onFilter }: DAGJobsRunListProps) {
  const snapshot = plane.snapshot;
  const runs = useMemo(() => (snapshot?.runs ?? []).filter((run) => summaryMatches(run, filter)), [snapshot, filter]);
  const groups = useMemo(() => runGroups(runs), [runs]);
  const more = snapshot?.has_more === true;
  const filterCount = (kind: RunFilter) => {
    if (!snapshot) return count(undefined);
    const value = snapshot.runs.filter((run) => summaryMatches(run, kind)).length;
    return more ? `${value}+` : count(value);
  };
  const emptyText = !snapshot ? 'No job snapshot observed.' : snapshot.runs.length === 0 ? 'No runs yet.' : 'No runs match this filter.';
  const pageActions = snapshot && (plane.beforeSequence !== undefined || (more && snapshot.next_before_sequence !== undefined))
    ? <div className="dagJobs__page-actions">
      {plane.beforeSequence !== undefined && <button type="button" onClick={() => plane.changePage()}>Newer runs</button>}
      {more && snapshot.next_before_sequence !== undefined && <button type="button" onClick={() => plane.changePage(snapshot.next_before_sequence)}>Older runs</button>}
    </div>
    : null;
  return <aside className="dagJobs__runList" aria-label="Job run list">
    <div className="dagJobs__filters" role="toolbar" aria-label="Job filters">
      {(['all', 'active', 'holds', 'failed'] as const).map((kind) => <button type="button" className="target-size" data-filter={kind} key={kind} aria-pressed={filter === kind} onClick={() => onFilter(kind)}><span>{FILTER_LABELS[kind]}</span><span>{filterCount(kind)}</span></button>)}
    </div>
    {runs.length === 0 ? <p className="dagJobs__runListEmpty">{emptyText}</p> : groups.map((group) => <section key={group.label}><h3>{group.label}</h3>{group.rows.map((item) => {
      const tone = stateTone(item.state);
      return <button type="button" key={item.run_id} className={item.run_id === plane.selectedRunId ? 'dagJobs__run--selected' : ''} aria-pressed={item.run_id === plane.selectedRunId} onClick={() => plane.selectRun(item.run_id)}><span className="dagJobs__runName" data-tone={tone}><span className="dagJobs__runTitleText" title={item.title || item.run_id}>{item.title || item.run_id}</span><b data-state={item.state}>{runStateLabel(item.state)}</b></span><span className="dagJobs__runMeta">{item.progress && item.progress.total > 0 ? <span className="dagJobs__runBar" data-tone={tone}><i style={{ width: `${Math.round((item.progress.completed / item.progress.total) * 100)}%` }} /></span> : <span className="dagJobs__runBar" data-tone={tone} aria-hidden="true" />}<small className="dagJobs__runCount">{item.progress ? `${item.progress.completed}/${item.progress.total}` : 'no task counts'}</small><small title={dateText(item.created_at)}>{ageText(item.created_at)}</small></span></button>;
    })}</section>)}
    {pageActions}
  </aside>;
}

export default DAGJobsRunList;
