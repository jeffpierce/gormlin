export type JobState = 'accepted' | 'starting' | 'running' | 'terminal';
export type JobOutcome = 'succeeded' | 'failed' | 'cancelled' | 'interrupted_unknown' | string;

export interface JobTarget {
  readonly job_id: string;
  readonly job_attempt_id: string;
}

export interface JobCommand {
  readonly command: string;
  readonly args: readonly string[];
  readonly runtime: string;
  readonly workdir: string;
  readonly resolved_workdir: string;
  readonly resolved_runtime: string;
  readonly executable: string;
  readonly argv: readonly string[];
}

export interface JobRecord extends JobTarget {
  readonly producer: Readonly<Record<string, unknown>>;
  readonly command: JobCommand;
  readonly request_digest: string;
  readonly receipt_id: string;
  readonly state: JobState;
  readonly outcome?: JobOutcome;
  readonly control_revision: number;
  readonly cancel_requested: boolean;
  readonly shutdown_requested: boolean;
  readonly process?: Readonly<Record<string, unknown>> | null;
  readonly exit?: Readonly<Record<string, unknown>> | null;
  readonly reason_code?: string;
  readonly created_at: string;
  readonly updated_at: string;
}

export interface JobAction {
  readonly receipt: Readonly<Record<string, unknown>>;
  readonly state: string;
  readonly reason_code?: string;
  readonly updated_at: string;
}

export interface JobOutputCoverage extends JobTarget {
  readonly durable_through: number;
  readonly observed_through?: number | null;
  readonly retained_bytes: number;
  readonly dropped_bytes: number;
  readonly reserved_bytes: number;
  readonly reserved_chunks: number;
  readonly closed: boolean;
  readonly drain_complete: boolean;
  readonly unknown_tail: boolean;
  readonly loss_reasons: readonly string[];
}

export interface JobOutputPart {
  readonly start: number;
  readonly end: number;
  readonly source?: 'stdout' | 'stderr' | string;
  readonly data_base64?: string;
  readonly gap: boolean;
  readonly gap_reason?: string;
}

export interface JobOutputPage {
  readonly coverage: JobOutputCoverage;
  readonly requested_cursor: number;
  readonly next_cursor: number;
  readonly parts: readonly JobOutputPart[];
  readonly has_more: boolean;
}

export interface JobList {
  readonly jobs: readonly JobRecord[];
  readonly next_cursor?: string;
}

export interface JobStatus {
  readonly job: JobRecord;
  readonly output?: JobOutputCoverage | null;
  readonly output_unavailable: boolean;
  readonly actions: readonly JobAction[];
  readonly can_cancel: boolean;
  readonly owner_observation?: Readonly<Record<string, unknown>> | null;
}

export interface JobListQuery { readonly limit?: number; readonly cursor?: string; }
export interface JobOutputQuery extends JobTarget { readonly cursor?: number; readonly max_bytes?: number; }
export interface JobCancelCommand extends JobTarget { readonly command_id: string; readonly expected_revision: number; }
export interface JobCancelAdmission { readonly job: JobRecord; readonly action: JobAction; readonly replayed: boolean; }

export interface JobsClient {
  readonly jobsList: (query?: JobListQuery) => Promise<JobList>;
  readonly jobsStatus: (target: JobTarget) => Promise<JobStatus>;
  readonly jobsOutput: (query: JobOutputQuery) => Promise<JobOutputPage>;
  readonly jobsCancel: (command: JobCancelCommand) => Promise<JobCancelAdmission>;
}
