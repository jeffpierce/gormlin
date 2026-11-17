import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import { useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { ageText, dateText, runStateLabel, stateTone } from './DAGJobsShared';
import { runRowMenu } from './runRowMenu';
import { copyFromRowMenu, openFromRowMenu } from './rowMenuActions';

export interface DAGJobsRunRowProps {
  readonly run: DAGRunSummary;
  readonly selected: boolean;
  readonly onSelect: (runId: string) => void;
  /** The run header's Stop DAG is available for this run (it stops the selected run only). */
  readonly canStop: boolean;
  readonly onStop: () => void;
  readonly onOpenConversation?: (id: string) => Promise<void>;
}

/** One run in the Jobs run list; its menu opens it, its parent conversation, copies its id, and stops it when Stop DAG would. */
export function DAGJobsRunRow({ run, selected, onSelect, canStop, onStop, onOpenConversation }: DAGJobsRunRowProps) {
  const tone = stateTone(run.state);
  const age = ageText(run.created_at);
  const name = run.title || 'Untitled run';
  const parent = onOpenConversation && run.parent.conversation_id ? run.parent.conversation_id : undefined;
  const menu = useRowMenu({ surface: 'jobs', kind: 'run', state: run.state, id: run.run_id, label: `Run actions for ${name}` },
    bindRowMenu(runRowMenu({ runId: run.run_id, open: selected, parentConversationId: parent, canStop: selected && canStop }), {
      open_run: () => onSelect(run.run_id), stop_run: onStop, copy_run_id: () => copyFromRowMenu(run.run_id, 'run ID', 'jobs'),
      open_parent: () => { if (onOpenConversation && parent) openFromRowMenu(onOpenConversation, parent, 'jobs'); } }));
  return <>
    <button type="button" className={selected ? 'dagJobs__run--selected' : ''} aria-pressed={selected} onClick={() => onSelect(run.run_id)} {...menu.rowProps} {...menu.triggerProps}><span className="dagJobs__runName" data-tone={tone}><span className="dagJobs__runTitleText" title={name}>{name}</span><b data-state={run.state}>{runStateLabel(run.state)}</b></span><span className="dagJobs__runMeta">{run.progress && run.progress.total > 0 ? <span className="dagJobs__runBar" data-tone={tone}><i style={{ width: `${Math.round((run.progress.completed / run.progress.total) * 100)}%` }} /></span> : <span className="dagJobs__runBar" data-tone={tone} aria-hidden="true" />}{run.progress && run.progress.total > 0 && <small className="dagJobs__runCount">{`${run.progress.completed}/${run.progress.total}`}</small>}{age !== 'time not observed' && <small title={dateText(run.created_at)}>{age}</small>}</span></button>
    {menu.element}
  </>;
}
