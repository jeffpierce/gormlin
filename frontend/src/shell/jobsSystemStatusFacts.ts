type Row = Record<string, unknown>;

function row(value: unknown): Row | null {
  if (typeof value === 'string') {
    // Match the Jobs tool's existing reply bound; large task instructions do
    // not make the observed title/state/progress disappear from this caption.
    if (value.length > 16 * 1024 * 1024) return null;
    try { return row(JSON.parse(value)); } catch { return null; }
  }
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : null;
}

function snapshot(value: unknown): Row | null {
  const result = row(value);
  return result?.schema_version === 'gormlin.dag.snapshot.v1' ? result : null;
}

function job(args: Row, result: Row | null): Row | null {
  const run = row(result?.run);
  if (typeof run?.run_id !== 'string' || run.run_id === '') return null;
  if (typeof args.run_id === 'string' && args.run_id !== '' && args.run_id !== run.run_id) return null;
  return run;
}

function title(run: Row): string {
  if (typeof run.title !== 'string') return '';
  const value = run.title.replace(/\s+/g, ' ').trim();
  return value.length <= 72 ? value : `${value.slice(0, 71)}…`;
}

function count(run: Row): string {
  const progress = row(run.progress);
  const total = progress?.total;
  const completed = progress?.completed;
  if (Number.isSafeInteger(total) && (total as number) >= 0 && Number.isSafeInteger(completed)
    && (completed as number) >= 0 && (completed as number) <= (total as number)) {
    return `${completed}/${total} ${total === 1 ? 'task' : 'tasks'}`;
  }
  return Array.isArray(run.tasks) ? `${run.tasks.length} ${run.tasks.length === 1 ? 'task' : 'tasks'}` : '';
}

/** Read the Jobs snapshot itself, never background-command or child status. */
export function describeJobsStatusAction(args: Row, rawResult?: string): string {
  const result = snapshot(rawResult);
  const run = job(args, result);
  if (run) {
    const name = title(run);
    return `Checked job${name ? ` · ${name}` : ''}`;
  }
  return typeof args.run_id === 'string' && args.run_id !== '' ? 'Check job' : result ? 'Checked jobs' : 'Check jobs';
}

export function describeJobsStatusResult(args: Row, rawResult: string): string {
  const result = snapshot(rawResult);
  if (!result) return 'Job status was not recognized';
  const run = job(args, result);
  if (!run) {
    if (typeof args.run_id === 'string' && args.run_id !== '') return 'The requested job was not returned';
    return Array.isArray(result.runs) ? `${result.runs.length} ${result.runs.length === 1 ? 'job' : 'jobs'} returned` : 'Job status returned';
  }
  const states: Record<string, string> = { pending: 'Pending', running: 'Running', held: 'Holding',
    completed: 'Completed', failed: 'Failed', cancelled: 'Cancelled', interrupted: 'Interrupted' };
  const state = typeof run.state === 'string' ? states[run.state] : undefined;
  return [state || 'Job status returned', count(run)].filter(Boolean).join(' · ');
}
