import { SchemaJobsActions, SchemaJobsCancel, SchemaJobsResolveResources, SchemaJobsGoalChoices, SchemaJobsGoalTag, SchemaJobsHeldResults, SchemaJobsHeldResultResolve, SchemaJobsList, SchemaJobsOutput, SchemaJobsStatus } from './generated/jobs.gen';
import type { GoalJobTagReceipt, HeldJobResultList, HeldJobResultResolveReply, JobResultResolutionChoice, JobActionPage, JobActionPageQuery, JobAdmission, JobResolveResourcesCommand, JobCancelAdmission, JobCancelCommand, JobGoalChoices, JobGoalTagRequest, JobList, JobOutputPage, JobStatus, JobTarget } from './generated/jobs.gen';

import type { ClientRequest } from './clientRequests';

/** state "unfinished" lists only the jobs that have not ended, however old (the host does not read finished or archived jobs for it). */
export interface JobListQuery { readonly limit?: number; readonly cursor?: string; readonly state?: 'unfinished' }
export interface JobOutputQuery extends JobTarget { readonly cursor?: number; readonly max_bytes?: number }

export interface JobsClient {
  readonly jobsList: (query?: JobListQuery, observeCorrelation?: (id: string) => void) => Promise<JobList>;
  readonly jobsStatus: (target: JobTarget, observeCorrelation?: (id: string) => void) => Promise<JobStatus>;
  readonly jobsActions: (query: JobActionPageQuery) => Promise<JobActionPage>;
  readonly jobsOutput: (query: JobOutputQuery) => Promise<JobOutputPage>;
  readonly jobsCancel: (command: JobCancelCommand) => Promise<JobCancelAdmission>;
  readonly jobsResolveResources: (command: JobResolveResourcesCommand) => Promise<JobAdmission>;
  readonly jobsGoalChoices: () => Promise<JobGoalChoices>;
  readonly jobsGoalTag: (request: JobGoalTagRequest) => Promise<GoalJobTagReceipt>;
  readonly jobsHeldResults: () => Promise<HeldJobResultList>;
  readonly jobsHeldResultResolve: (resultId: string, choice: JobResultResolutionChoice) => Promise<HeldJobResultResolveReply>;
}

export function newJobCommandId(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw new Error('Job cancellation identity is unavailable.');
  return globalThis.crypto.randomUUID();
}

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here. The page applies
// the same defaults and bounds the host enforces so a bad request fails at once.
export function jobsRequests(request: ClientRequest): JobsClient {
  return {
    async jobsList(query = {}, observeCorrelation) {
      const limit = query.limit ?? 50;
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error('Jobs list limit must be between 1 and 100.');
      const payload: Record<string, unknown> = { limit };
      if (query.cursor !== undefined) payload.cursor = query.cursor;
      if (query.state !== undefined) payload.state = query.state;
      return (await request('query', SchemaJobsList, payload, [SchemaJobsList], 30_000, observeCorrelation)) as JobList;
    },
    async jobsStatus(target, observeCorrelation) {
      return (await request('query', SchemaJobsStatus, { job_id: target.job_id, job_attempt_id: target.job_attempt_id }, [SchemaJobsStatus], 30_000, observeCorrelation)) as JobStatus;
    },
    async jobsActions(query) {
      const limit = query.limit ?? 50;
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error('Action history limit must be between 1 and 100.');
      return (await request('query', SchemaJobsActions, { job_id: query.job_id, job_attempt_id: query.job_attempt_id, cursor: query.cursor ?? '', limit }, [SchemaJobsActions], 30_000)) as JobActionPage;
    },
    async jobsOutput(query) {
      const maxBytes = query.max_bytes ?? 64 * 1024;
      if (!Number.isInteger(maxBytes) || maxBytes < 1 || maxBytes > 64 * 1024) throw new Error('Jobs output max_bytes must be between 1 and 65536.');
      const cursor = query.cursor ?? 0;
      if (!Number.isInteger(cursor) || cursor < 0) throw new Error('Jobs output cursor must be a nonnegative byte offset.');
      return (await request('query', SchemaJobsOutput, { job_id: query.job_id, job_attempt_id: query.job_attempt_id, cursor, max_bytes: maxBytes }, [SchemaJobsOutput], 30_000)) as JobOutputPage;
    },
    async jobsCancel(command) {
      return (await request('command', SchemaJobsCancel, {
        job_id: command.job_id, job_attempt_id: command.job_attempt_id,
        command_id: command.command_id,
      }, [SchemaJobsCancel], 30_000)) as JobCancelAdmission;
    },
    async jobsResolveResources(command) {
      return (await request('command', SchemaJobsResolveResources, {
        job_id: command.job_id, job_attempt_id: command.job_attempt_id,
      }, [SchemaJobsResolveResources], 30_000)) as JobAdmission;
    },
    async jobsGoalChoices() {
      return (await request('query', SchemaJobsGoalChoices, {}, [SchemaJobsGoalChoices], 30_000)) as JobGoalChoices;
    },
    async jobsGoalTag(tag) {
      return (await request('command', SchemaJobsGoalTag, { job_id: tag.job_id, goal_id: tag.goal_id, standing_agent_id: tag.standing_agent_id }, [SchemaJobsGoalTag], 30_000)) as GoalJobTagReceipt;
    },
    async jobsHeldResults() {
      return (await request('query', SchemaJobsHeldResults, {}, [SchemaJobsHeldResults], 30_000)) as HeldJobResultList;
    },
    async jobsHeldResultResolve(resultId, choice) {
      return (await request('command', SchemaJobsHeldResultResolve, { result_id: resultId, choice }, [SchemaJobsHeldResultResolve], 30_000)) as HeldJobResultResolveReply;
    },
  };
}
