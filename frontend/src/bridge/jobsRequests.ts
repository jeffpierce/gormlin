import { Schema } from './schemas';
import type {
  JobCancelAdmission, JobCancelCommand, JobList, JobListQuery, JobOutputPage, JobOutputQuery,
  JobStatus, JobTarget, JobsClient,
} from './jobsWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type JsonObject = Record<string, unknown>;

function object(value: unknown, label: string): JsonObject {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`);
  return value as JsonObject;
}
function stringValue(value: unknown, label: string): string {
  if (typeof value !== 'string' || value.length === 0) throw new Error(`Malformed ${label} reply.`);
  return value;
}
function integer(value: unknown, label: string): number {
  if (typeof value !== 'number' || !Number.isInteger(value)) throw new Error(`Malformed ${label} reply.`);
  return value;
}
function target(target: JobTarget, label: string): void {
  stringValue(target.job_id, `${label}.job_id`); stringValue(target.job_attempt_id, `${label}.job_attempt_id`);
}
function asList(value: unknown): JobList {
  const row = object(value, 'jobs list');
  if (!Array.isArray(row.jobs)) throw new Error('Malformed jobs list reply.');
  return row as unknown as JobList;
}
function asStatus(value: unknown): JobStatus {
  const row = object(value, 'job status'); object(row.job, 'job status.job');
  return row as unknown as JobStatus;
}
function asOutput(value: unknown): JobOutputPage {
  const row = object(value, 'job output');
  if (!Array.isArray(row.parts) || typeof row.coverage !== 'object' || row.coverage === null) throw new Error('Malformed job output reply.');
  return row as unknown as JobOutputPage;
}
function asCancel(value: unknown): JobCancelAdmission {
  const row = object(value, 'job cancellation'); object(row.job, 'job cancellation.job'); object(row.action, 'job cancellation.action');
  return row as unknown as JobCancelAdmission;
}
function boundedLimit(value: number | undefined): number {
  const limit = value ?? 50;
  if (!Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error('Jobs list limit must be between 1 and 100.');
  return limit;
}
function boundedOutputBytes(value: number | undefined): number {
  const max = value ?? 64 * 1024;
  if (!Number.isInteger(max) || max < 1 || max > 64 * 1024) throw new Error('Jobs output max_bytes must be between 1 and 65536.');
  return max;
}

export function newJobCommandId(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw new Error('Job cancellation identity is unavailable.');
  return globalThis.crypto.randomUUID();
}

export function jobsRequests(request: Request): JobsClient {
  return {
    async jobsList(query = {}): Promise<JobList> {
      const payload: JsonObject = { limit: boundedLimit(query.limit) };
      if (query.cursor !== undefined) payload.cursor = stringValue(query.cursor, 'jobs list cursor');
      return asList(await request('query', Schema.JobsList, payload, [Schema.JobsList], 30_000));
    },
    async jobsStatus(targetValue: JobTarget): Promise<JobStatus> {
      target(targetValue, 'job status');
      return asStatus(await request('query', Schema.JobsStatus, { job_id: targetValue.job_id, job_attempt_id: targetValue.job_attempt_id }, [Schema.JobsStatus], 30_000));
    },
    async jobsOutput(query: JobOutputQuery): Promise<JobOutputPage> {
      target(query, 'job output');
      const payload: JsonObject = { job_id: query.job_id, job_attempt_id: query.job_attempt_id, cursor: query.cursor ?? 0, max_bytes: boundedOutputBytes(query.max_bytes) };
      if (!Number.isInteger(payload.cursor) || Number(payload.cursor) < 0) throw new Error('Jobs output cursor must be a nonnegative byte offset.');
      return asOutput(await request('query', Schema.JobsOutput, payload, [Schema.JobsOutput], 30_000));
    },
    async jobsCancel(command: JobCancelCommand): Promise<JobCancelAdmission> {
      target(command, 'job cancellation'); stringValue(command.command_id, 'job cancellation command_id'); integer(command.expected_revision, 'job cancellation expected_revision');
      if (command.expected_revision < 1) throw new Error('Jobs cancellation expected_revision must be positive.');
      return asCancel(await request('command', Schema.JobsCancel, {
        job_id: command.job_id, job_attempt_id: command.job_attempt_id,
        command_id: command.command_id, expected_revision: command.expected_revision,
      }, [Schema.JobsCancel], 30_000));
    },
  };
}
