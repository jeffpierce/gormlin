import type { ReactElement } from 'react';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import type { PresentationState } from '../state-vocab';
import { copyFromRowMenu } from '../control-plane/rowMenuActions';
import { commandJobMenu } from './commandJobMenu';

export interface JobsListRowProps {
  readonly job: JobRecord;
  readonly state: PresentationState;
  readonly label: string;
  readonly shortId: string;
  readonly selected: boolean;
  readonly onSelect: (job: JobRecord) => void;
  /** The panel's Cancel command applies to this (selected) job now. */
  readonly canCancel: boolean;
  readonly onCancel: () => void;
}

const commandText = (job: JobRecord): string => [job.command?.command || job.command?.executable || '', ...(job.command?.args ?? [])].join(' ').trim();

/** One command job in the list; its menu shows its output, copies its id or command, and cancels it when the panel's Cancel would. */
export function JobsListRow({ job, state, label, shortId, selected, onSelect, canCancel, onCancel }: JobsListRowProps): ReactElement {
  const command = commandText(job);
  const menu = useRowMenu({ surface: 'admin', kind: 'command_job', state: job.state === 'terminal' ? job.outcome ?? 'terminal' : job.state, id: job.job_id, label: `Command job actions for ${label}` },
    bindRowMenu(commandJobMenu({ jobId: job.job_id, selected, hasCommand: command !== '', canCancel }), {
      show_output: () => onSelect(job), cancel: onCancel,
      copy_job_id: () => copyFromRowMenu(job.job_id, 'job ID', 'admin'), copy_command: () => copyFromRowMenu(command, 'command', 'admin') }));
  return <>
    <button type="button" aria-pressed={selected} aria-current={selected ? 'true' : undefined} className={`jobs__row${selected ? ' jobs__row--selected' : ''}`} onClick={() => onSelect(job)} {...menu.rowProps} {...menu.triggerProps}><StatusIndicator state={state} /><span className="jobs__row-command">{label}</span><span className="jobs__row-id">{shortId}</span></button>
    {menu.element}
  </>;
}
