import { describeJobsStatusAction, describeJobsStatusResult } from './jobsSystemStatusFacts';

type Row = Record<string, unknown>;

function row(value: unknown): Row | null {
  if (typeof value === 'string') {
    if (value.length > 1_048_576) return null;
    try { return row(JSON.parse(value)); } catch { return null; }
  }
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : null;
}

function title(args: Row): string {
  if (typeof args.title !== 'string') return '';
  const value = args.title.replace(/\s+/g, ' ').trim();
  return value.length <= 72 ? value : `${value.slice(0, 71)}…`;
}

function submission(raw: unknown): Row | null {
  const result = row(raw);
  if (result?.schema_version !== 'gormlin.dag.mutation.v1' || result.disposition !== 'created'
    || !['command_id', 'receipt_id', 'run_id'].every((key) => typeof result[key] === 'string' && result[key] !== '')
    || !Number.isSafeInteger(result.revision) || (result.revision as number) <= 0
    || typeof result.replayed !== 'boolean') return null;
  return result;
}

/** Jobs-system creation is a canonical mutation, distinct from background exec jobs. */
export function describeJobsSystemAction(rawArguments: unknown, rawResult?: string): string | null {
  const args = row(rawArguments);
  if (args?.action === 'status') return describeJobsStatusAction(args, rawResult);
  if (args?.action !== 'spec_submit') return null;
  const result = submission(rawResult);
  const action = result ? result.replayed ? 'Job already submitted' : 'Submitted job' : 'Submit job';
  const name = title(args);
  return `${action}${name ? ` · ${name}` : ''}`;
}

export function describeJobsSystemResult(rawArguments: unknown, rawResult: string): string | null {
  const args = row(rawArguments);
  if (args?.action === 'status') return describeJobsStatusResult(args, rawResult);
  if (args?.action !== 'spec_submit') return null;
  if (!submission(rawResult)) return 'Job submission was not confirmed';
  // The created mutation confirms this exact accepted definition. It does not
  // contain task count or execution outcomes; count only the retained request.
  if (!Array.isArray(args.tasks) || args.tasks.length < 1 || args.tasks.length > 32
    || args.tasks.some((task) => row(task) === null)) return 'Submission recorded';
  return `${args.tasks.length} ${args.tasks.length === 1 ? 'task' : 'tasks'}`;
}
