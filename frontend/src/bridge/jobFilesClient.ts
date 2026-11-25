import { SchemaJobsArchive, SchemaJobsArchived, SchemaJobsArchivedPage, SchemaJobsArchivedChildReview, SchemaJobsDelete, SchemaJobsUnarchive } from './generated/jobFiles.gen';
import type { ArchivedJobList, ArchivedJobPage, ArchivedChildReviewReply } from './generated/jobFiles.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface JobFilesClient {
  readonly jobsArchive: (jobId: string) => Promise<void>;
  readonly jobsUnarchive: (jobId: string) => Promise<void>;
  readonly jobsDelete: (jobId: string, archiveMonth?: string) => Promise<void>;
  readonly jobsArchived: () => Promise<ArchivedJobList>;
  readonly jobsArchivedPage: (cursor?: string) => Promise<ArchivedJobPage>;
  readonly jobsArchivedChildReview: (jobId: string) => Promise<ArchivedChildReviewReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function jobFilesRequests(request: Request): JobFilesClient {
  const command = async (schema: string, jobId: string, archiveMonth?: string) => {
    if (jobId === '') throw new Error('A job id is required.');
    await request('command', schema, { job_id: jobId, ...(archiveMonth ? { archive_month: archiveMonth } : {}) }, [schema], 30_000);
  };
  return {
    jobsArchive: (id) => command(SchemaJobsArchive, id),
    jobsUnarchive: (id) => command(SchemaJobsUnarchive, id),
    jobsDelete: (id, month) => command(SchemaJobsDelete, id, month),
    async jobsArchived() { return (await request('query', SchemaJobsArchived, {}, [SchemaJobsArchived], 30_000)) as ArchivedJobList; },
    async jobsArchivedPage(cursor) { return (await request('query', SchemaJobsArchivedPage, cursor ? { cursor } : {}, [SchemaJobsArchivedPage], 30_000)) as ArchivedJobPage; },
    async jobsArchivedChildReview(id) { return (await request('query', SchemaJobsArchivedChildReview, { job_id: id }, [SchemaJobsArchivedChildReview], 30_000)) as ArchivedChildReviewReply; },
  };
}
