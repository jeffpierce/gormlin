/** Archive, unarchive and delete of job files, and the Archived view (gormlin.jobs.*.v1, route_job_files.go). */
export interface ArchivedJob {
  readonly id: string;
  readonly kind: string;
  readonly title: string;
  readonly state: string;
  readonly cause: string;
  readonly created_at: string;
  readonly updated_at: string;
  readonly owner_conversation_id: string;
}

/** The newest archived jobs and how many exist in all. */
export interface ArchivedJobs { readonly jobs: readonly ArchivedJob[]; readonly total: number }

export interface JobFilesClient {
  readonly jobsArchive: (jobId: string) => Promise<void>;
  readonly jobsUnarchive: (jobId: string) => Promise<void>;
  readonly jobsDelete: (jobId: string) => Promise<void>;
  readonly jobsArchived: () => Promise<ArchivedJobs>;
}
