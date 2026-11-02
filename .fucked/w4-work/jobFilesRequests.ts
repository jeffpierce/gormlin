import { Schema } from './schemas';
import type { ArchivedJobList, JobFilesClient } from './generated/jobFiles.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

function jobId(value: string): string {
  if (typeof value !== 'string' || value === '') throw new Error('A job id is required.');
  return value;
}
function asArchived(value: unknown): ArchivedJobList {
  const row = value as { jobs?: unknown; total?: unknown } | null;
  if (typeof row !== 'object' || row === null || !Array.isArray(row.jobs) || typeof row.total !== 'number') throw new Error('Malformed archived jobs reply.');
  return row as ArchivedJobList;
}

export function jobFilesRequests(request: Request): JobFilesClient {
  const command = async (schema: string, id: string) => { await request('command', schema, { job_id: jobId(id) }, [schema], 30_000); };
  return {
    jobsArchive: (id) => command(Schema.JobsArchive, id),
    jobsUnarchive: (id) => command(Schema.JobsUnarchive, id),
    jobsDelete: (id) => command(Schema.JobsDelete, id),
    async jobsArchived() { return asArchived(await request('query', Schema.JobsArchived, {}, [Schema.JobsArchived], 30_000)); },
  };
}
