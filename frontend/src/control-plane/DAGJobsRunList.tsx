import { useMemo } from 'react';
import '../primitives/target-size/target-size.css';
import type { ControlPlane } from './useControlPlane';
import { FILTER_LABELS, count, runGroups, summaryMatches, type RunFilter } from './DAGJobsShared';
import { CodedMessage } from '../shell/CodedMessage';
import { DAGJobsRunRow } from './DAGJobsRunRow';

export interface DAGJobsRunListProps {
  readonly plane: ControlPlane;
  readonly filter: RunFilter;
  readonly onFilter: (filter: RunFilter) => void;
  /** The run header's Stop DAG is available now; a run row's menu offers Stop run only for the selected run then. */
  readonly canStopSelected?: boolean;
  readonly onOpenConversation?: (id: string) => Promise<void>;
}

/**
 * Literal Jobs run filters and list. Counts cover the runs read so far and carry a plus while the host
 * has more; Newer and Older page through the host's run list.
 */
export function DAGJobsRunList({ plane, filter, onFilter, canStopSelected = false, onOpenConversation }: DAGJobsRunListProps) {
  const { page: snapshot, error, loading, pageMatches, refresh } = plane.runPage;
  const runs = useMemo(() => (snapshot?.runs ?? []).filter((run) => summaryMatches(run, filter)), [snapshot, filter]);
  const groups = useMemo(() => runGroups(runs), [runs]);
  const more = snapshot?.has_more === true;
  const filterCount = (kind: RunFilter) => {
    if (!snapshot) return '';
    const value = snapshot.runs.filter((run) => summaryMatches(run, kind)).length;
    return more ? `${value}+` : count(value);
  };
  // Before the first read nothing is drawn; with no runs at all, one line and no filters.
  const noRuns = !!snapshot && snapshot.runs.length === 0 && plane.beforeSequence === undefined;
  const emptyText = !snapshot ? null : snapshot.runs.length === 0 ? (plane.beforeSequence === undefined ? 'No runs yet.' : 'No older runs on this page.') : 'No runs match this filter.';
  const pageActions = snapshot && (plane.beforeSequence !== undefined || (more && snapshot.next_before_sequence !== undefined))
    ? <div className="dagJobs__page-actions">
      {plane.beforeSequence !== undefined && <button type="button" onClick={() => plane.changePage()}>Newer runs</button>}
      {more && snapshot.next_before_sequence !== undefined && <button type="button" disabled={!pageMatches} onClick={() => plane.changePage(snapshot.next_before_sequence, 'next_before_run_id' in snapshot ? snapshot.next_before_run_id : undefined)}>Older runs</button>}
    </div>
    : null;
  return <aside className="dagJobs__runList" aria-label="Job run list">
    {error ? <p role="status">{snapshot ? 'Showing the last run page. ' : ''}<CodedMessage text={error} /> <button type="button" onClick={() => { void refresh().catch(() => undefined); }}>Refresh runs</button></p>
      : (loading && !snapshot || snapshot && !pageMatches) && <p role="status">{snapshot ? 'Reading another page. Showing the last page.' : 'Reading job runs…'}</p>}
    {snapshot?.authority_fallback && <p role="status">Showing available runs from the existing catalog. Some runs may be missing.</p>}
    {snapshot && !noRuns && <div className="dagJobs__filters" role="toolbar" aria-label="Job filters">
      {(['all', 'active', 'holds', 'failed'] as const).map((kind) => <button type="button" className="target-size" data-filter={kind} key={kind} aria-pressed={filter === kind} onClick={() => onFilter(kind)}><span>{FILTER_LABELS[kind]}</span><span>{filterCount(kind)}</span></button>)}
    </div>}
    {runs.length === 0 ? emptyText && <p className="dagJobs__runListEmpty">{emptyText}</p> : groups.map((group) => <section key={group.label}><h3>{group.label}</h3>{group.rows.map((item) => <DAGJobsRunRow key={item.run_id} run={item}
      selected={item.run_id === plane.selectedRunId} onSelect={plane.selectRun} canStop={canStopSelected} onStop={plane.stopRun} onOpenConversation={onOpenConversation} />)}</section>)}
    {pageActions}
  </aside>;
}

export default DAGJobsRunList;
