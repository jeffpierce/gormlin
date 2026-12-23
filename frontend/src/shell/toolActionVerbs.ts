// One caption per action for the folded families. Each action names what ran,
// so a refused retire never reads like a list (and a dag cancel never reads
// like a child-work cancel). Presentation only; keys are the unfolded names.
// Each entry is [what ran, what could not be done]: a refused or failed call
// reads "Could not <second>", never the success verb.
type Verb = readonly [done: string, couldNot: string];
const verbs: Record<string, Record<string, Verb>> = {
  standing_agent: {
    list: ['Listed standing agents', 'list standing agents'], retired: ['Listed retired standing agents', 'list retired standing agents'],
    get: ['Opened a standing agent', 'open a standing agent'], save: ['Saved a standing agent', 'save a standing agent'],
    retire: ['Retired a standing agent', 'retire a standing agent'], restore: ['Restored a retired standing agent', 'restore a retired standing agent'],
  },
  jobs: {
    list: ['Listed jobs', 'list jobs'], status: ['Checked a job', 'check a job'], output: ['Read job output', 'read job output'],
    cancel: ['Requested job cancellation', 'request job cancellation'], archive: ['Archived a job', 'archive a job'],
    unarchive: ['Unarchived a job', 'unarchive a job'], delete: ['Deleted a job', 'delete a job'], archived: ['Listed archived jobs', 'list archived jobs'],
  },
  goals: {
    read: ['Read a goal', 'read a goal'], create: ['Created a goal', 'create a goal'], progress: ['Reported goal progress', 'report goal progress'],
    revise: ['Revised a goal', 'revise a goal'], block: ['Marked a goal blocked', 'mark a goal blocked'], complete: ['Completed a goal', 'complete a goal'],
    pause: ['Paused a goal', 'pause a goal'], resume: ['Resumed a goal', 'resume a goal'], stop: ['Stopped a goal', 'stop a goal'],
  },
  dag: {
    cancel: ['Cancelled a DAG run', 'cancel a DAG run'], retry: ['Retried a DAG task', 'retry a DAG task'], stop_run: ['Stopped a DAG run', 'stop a DAG run'],
    log_completed: ['Logged completed work', 'log completed work'], log_suggested: ['Logged suggested work', 'log suggested work'], log_verdict: ['Logged review verdict', 'log review verdict'],
  },
  task_complete: { '': ['Completed the task', 'complete the task'] },
  conversations: {
    list: ['Listed conversations', 'list conversations'], archived: ['Listed archived conversations', 'list archived conversations'],
    archive: ['Archived a conversation', 'archive a conversation'], unarchive: ['Unarchived a conversation', 'unarchive a conversation'],
    delete: ['Deleted a conversation', 'delete a conversation'],
  },
  schedule: {
    list: ['Listed schedules', 'list schedules'], create: ['Created a schedule', 'create a schedule'], update: ['Updated a schedule', 'update a schedule'],
    delete: ['Deleted a schedule', 'delete a schedule'], pause_all: ['Paused all schedules', 'pause all schedules'], resume_all: ['Resumed all schedules', 'resume all schedules'],
  },
  recent_actions: { list: ['Reviewed recent actions', 'review recent actions'], detail: ['Read a recent action in detail', 'read a recent action in detail'] },
};

export function actionVerb(name: string, action: string): string | null {
  return verbs[name]?.[action]?.[0] ?? null;
}

/** The "Could not ..." caption for a failed call whose success caption was `caption`; null when this family does not own it. */
export function failedActionVerb(name: string, caption: string): string | null {
  const found = Object.values(verbs[name] ?? {}).find((verb) => verb[0] === caption);
  return found === undefined ? null : `Could not ${found[1]}`;
}
