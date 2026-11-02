import { SchemaJobsArchive, SchemaJobsArchived, SchemaJobsDelete, SchemaJobsUnarchive } from './generated/jobFiles.gen';
import type { ArchivedJobList } from './generated/jobFiles.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface JobFilesClient {
  readonly jobsArchive: (jobId: string) => Promise<void>;
  readonly jobsUnarchive: (jobId: string) => Promise<void>;
  readonly jobsDelete: (jobId: string) => Promise<void>;
  readonly jobsArchived: () => Promise<ArchivedJobList>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function jobFilesRequests(request: Request): JobFilesClient {
  const command = async (schema: string, jobId: string) => {
    if (jobId === '') throw new Error('A job id is required.');
    await request('command', schema, { job_id: jobId }, [schema], 30_000);
  };
  return {
    jobsArchive: (id) => command(SchemaJobsArchive, id),
    jobsUnarchive: (id) => command(SchemaJobsUnarchive, id),
    jobsDelete: (id) => command(SchemaJobsDelete, id),
    async jobsArchived() { return (await request('query', SchemaJobsArchived, {}, [SchemaJobsArchived], 30_000)) as ArchivedJobList; },
  };
}
