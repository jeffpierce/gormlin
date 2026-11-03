// One caption per action for the folded families. Each action names what ran,
// so a refused retire never reads like a list (and a dag cancel never reads
// like a child-work cancel). Presentation only; keys are the unfolded names.
const verbs: Record<string, Record<string, string>> = {
  standing_agent: {
    list: 'Listed standing agents', retired: 'Listed retired standing agents', get: 'Opened a standing agent',
    save: 'Saved a standing agent', retire: 'Retired a standing agent', restore: 'Restored a retired standing agent',
  },
  jobs: {
    list: 'Listed jobs', status: 'Checked a job', output: 'Read job output', cancel: 'Requested job cancellation',
    archive: 'Archived a job', unarchive: 'Unarchived a job', delete: 'Deleted a job', archived: 'Listed archived jobs',
  },
  dag: {
    cancel: 'Cancelled a DAG run', retry: 'Retried a DAG task', stop_run: 'Stopped a DAG run',
    log_completed: 'Logged completed work', log_suggested: 'Logged suggested work',
  },
  conversations: {
    list: 'Listed conversations', archived: 'Listed archived conversations', archive: 'Archived a conversation',
    unarchive: 'Unarchived a conversation', delete: 'Deleted a conversation',
  },
  schedule: {
    list: 'Listed schedules', create: 'Created a schedule', update: 'Updated a schedule', delete: 'Deleted a schedule',
    pause_all: 'Paused all schedules', resume_all: 'Resumed all schedules',
  },
  recent_actions: { list: 'Reviewed recent actions', detail: 'Read a recent action in detail' },
};

export function actionVerb(name: string, action: string): string | null {
  return verbs[name]?.[action] ?? null;
}
