import {
  PALACE_INDEX_CONTROL,
  PALACE_INDEX_DEADLINE_MS,
  PALACE_INDEX_PAGE_SIZE,
  PALACE_INDEX_START,
  PALACE_INDEX_STATUS,
  type PalaceIndexClient,
  type PalaceIndexControl,
  type PalaceIndexQuery,
  type PalaceIndexRun,
  type PalaceIndexStart,
  type PalaceIndexStatus,
} from './palaceIndexWire';
import type { PalaceEmbeddingProfile } from './palaceSemanticWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;

const object = (value: unknown, label: string): ObjectValue => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`);
  return value as ObjectValue;
};
const text = (value: unknown, label: string, empty = false): string => {
  if (typeof value !== 'string' || (!empty && value.length === 0)) throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string, zero = false): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || (zero ? value < 0 : value <= 0)) throw new Error(`Malformed ${label}.`);
  return value;
};
const oneOf = <T extends string>(value: unknown, values: readonly T[], label: string): T => {
  if (typeof value !== 'string' || !values.includes(value as T)) throw new Error(`Malformed ${label}.`);
  return value as T;
};
const profile = (value: unknown, label: string): PalaceEmbeddingProfile => {
  const row = object(value, label);
  const digest = text(row.model_digest, `${label}.model_digest`);
  const scheme = text(row.input_scheme, `${label}.input_scheme`);
  const dimensions = integer(row.dimensions, `${label}.dimensions`);
  if (dimensions > 65536 || !/^[0-9a-f]{64}$/.test(digest) || scheme !== 'subject+content-v2') throw new Error(`Malformed ${label} profile.`);
  return {
    config_revision: integer(row.config_revision, `${label}.config_revision`, true),
    model: text(row.model, `${label}.model`),
    model_digest: digest,
    input_scheme: scheme,
    dimensions,
  };
};
const issue = (value: unknown, label: string) => {
  const row = object(value, label);
  return {
    memory_id: integer(row.memory_id, `${label}.memory_id`),
    state: text(row.state, `${label}.state`),
    code: text(row.code, `${label}.code`),
    message: text(row.message, `${label}.message`, true),
  };
};
const run = (value: unknown): PalaceIndexRun => {
  const row = object(value, 'Palace index run');
  const total = integer(row.total, 'index.total', true);
  const pending = integer(row.pending, 'index.pending', true);
  const succeeded = integer(row.succeeded, 'index.succeeded', true);
  const failed = integer(row.failed, 'index.failed', true);
  const stale = integer(row.stale, 'index.stale', true);
  if (total !== pending + succeeded + failed + stale) throw new Error('Malformed Palace index counters.');
  const issues = row.issues;
  if (!Array.isArray(issues) || issues.length > PALACE_INDEX_PAGE_SIZE) throw new Error('Malformed Palace index issues.');
  const issueTotal = integer(row.issue_total, 'index.issue_total', true);
  const issueOffset = integer(row.issue_offset, 'index.issue_offset', true);
  if (issues.length > Math.max(0, issueTotal - issueOffset)) throw new Error('Malformed Palace index issue page.');
  return {
    run_id: text(row.run_id, 'index.run_id'),
    database: text(row.database, 'index.database'),
    revision: integer(row.revision, 'index.revision', true),
    attempt: integer(row.attempt, 'index.attempt'),
    state: oneOf(row.state, ['queued', 'running', 'stopping', 'stopped', 'interrupted', 'completed', 'completed_errors'], 'index.state'),
    mode: oneOf(row.mode, ['missing', 'repair', 'all'], 'index.mode'),
    archive: oneOf(row.archive, ['active', 'archived', 'all'], 'index.archive'),
    profile: profile(row.profile, 'index.profile'),
    created_at: text(row.created_at, 'index.created_at'),
    updated_at: text(row.updated_at, 'index.updated_at'),
    total, pending, succeeded, failed, stale,
    ...(row.current_memory_id === undefined ? {} : { current_memory_id: integer(row.current_memory_id, 'index.current_memory_id') }),
    last_error: row.last_error === undefined ? '' : text(row.last_error, 'index.last_error', true),
    issue_total: issueTotal,
    issue_offset: issueOffset,
    issues: issues.map((item, index) => issue(item, `index.issues[${index}]`)),
  };
};
const status = (value: unknown): PalaceIndexStatus => {
  const row = object(value, 'Palace index status');
  return { database: text(row.database, 'index.database'), run: row.run === null ? null : run(row.run) };
};
const bytes = (value: string): number => new TextEncoder().encode(value).length;
const commandID = (value: string): void => { if (!value || bytes(value) > 128) throw new Error('Invalid Palace index command ID.'); };
const archive = (value: string): void => { if (!['active', 'archived', 'all'].includes(value)) throw new Error('Invalid Palace index archive.'); };
const mode = (value: string): void => { if (!['missing', 'repair', 'all'].includes(value)) throw new Error('Invalid Palace index mode.'); };

export function palaceIndexRequests(request: Request): PalaceIndexClient {
  const command = (schema: string, payload: Record<string, unknown>) => request('command', schema, payload, [schema], PALACE_INDEX_DEADLINE_MS);
  const query = (payload: Record<string, unknown>) => request('query', PALACE_INDEX_STATUS, payload, [PALACE_INDEX_STATUS], 30_000);
  return {
    palaceIndexStart: (payload: PalaceIndexStart) => {
      commandID(payload.command_id);
      if (!payload.database) throw new Error('Invalid Palace index database.');
      archive(payload.archive);
      mode(payload.mode);
      return command(PALACE_INDEX_START, payload as unknown as Record<string, unknown>).then((value) => {
        const result = run(value);
        if (result.database !== payload.database || result.run_id !== payload.command_id || result.archive !== payload.archive || result.mode !== payload.mode) throw new Error('Palace index start receipt does not match the frozen command.');
        return result;
      });
    },
    palaceIndexStatus: (payload: PalaceIndexQuery) => {
      if (!payload.database || (payload.issue_offset !== undefined && (!Number.isSafeInteger(payload.issue_offset) || payload.issue_offset < 0))) return Promise.reject(new Error('Invalid Palace index status query.'));
      return query({ database: payload.database, ...(payload.run_id ? { run_id: payload.run_id } : {}), issue_offset: payload.issue_offset ?? 0 }).then((value) => {
        const result = status(value);
        if (result.database !== payload.database || (result.run !== null && result.run.database !== payload.database) || (payload.run_id && result.run !== null && result.run.run_id !== payload.run_id)) throw new Error('Palace index status targeted a different database or run.');
        return result;
      });
    },
    palaceIndexControl: (payload: PalaceIndexControl) => {
      commandID(payload.command_id);
      if (!payload.database || !payload.run_id || !Number.isSafeInteger(payload.expected_attempt) || payload.expected_attempt < 1 || !['stop', 'resume'].includes(payload.action)) return Promise.reject(new Error('Invalid Palace index control.'));
      return command(PALACE_INDEX_CONTROL, payload as unknown as Record<string, unknown>).then((value) => {
        const result = run(value);
        if (result.database !== payload.database || result.run_id !== payload.run_id) throw new Error('Palace index control targeted a different run.');
        return result;
      });
    },
  };
}
