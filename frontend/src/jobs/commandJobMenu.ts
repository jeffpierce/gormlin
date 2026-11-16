import type { RowMenuChoice } from '../primitives/menu/rowMenuTypes';

export type CommandJobMenuKey = 'show_output' | 'copy_job_id' | 'copy_command' | 'cancel';

export interface CommandJobFacts {
  readonly jobId: string;
  /** The job is the selected one, so its output is already shown. */
  readonly selected: boolean;
  /** The host reported the command the job runs. */
  readonly hasCommand: boolean;
  /** The panel's Cancel command is available for this job now (it reads the selected job's current status). */
  readonly canCancel: boolean;
}

/** A command job's menu in the command jobs list. */
export function commandJobMenu(facts: CommandJobFacts): RowMenuChoice<CommandJobMenuKey>[] {
  const items: RowMenuChoice<CommandJobMenuKey>[] = [];
  if (!facts.selected) items.push({ key: 'show_output', label: 'Show output', group: 'open', actedOn: facts.jobId });
  items.push({ key: 'copy_job_id', label: 'Copy job ID', group: 'copy', actedOn: facts.jobId });
  if (facts.hasCommand) items.push({ key: 'copy_command', label: 'Copy command', group: 'copy', actedOn: facts.jobId });
  if (facts.selected && facts.canCancel) items.push({ key: 'cancel', label: 'Cancel command', group: 'danger', actedOn: facts.jobId });
  return items;
}
