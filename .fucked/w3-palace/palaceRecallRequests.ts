import type { PalaceMemorySummary } from './palaceWire';
import type { PalaceEmbeddingProfile } from './palaceSemanticWire';
import {
  PALACE_RECALL_DEADLINE_MS, PALACE_RECALL_MAX_DATABASES, PALACE_RECALL_MAX_LIMIT,
  PALACE_RECALL_MAX_QUERY_BYTES, PALACE_RECALL_MIN_LIMIT, PALACE_RECALL_QUERY,
  PALACE_RECALL_SCOPE_MULTI, PALACE_RECALL_SCOPE_SINGLE,
  type PalaceRecallArchive, type PalaceRecallDegradation, type PalaceRecallEvidence,
  type PalaceRecallGateReason, type PalaceRecallGeneration, type PalaceRecallItem,
  type PalaceRecallManyQuery, type PalaceRecallPage, type PalaceRecallSingleQuery,
} from './palaceRecallWire';

// palaceRecallRequests.ts — the validating client for
// gormlin.palace.recall.query.v1. A host reply is untrusted input: every field
// the surface renders is narrowed here, and a malformed page is an error rather
// than a partially-rendered one. No memory content and no vector is expected
// from this reply, so none is accepted.

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;

const object = (value: unknown, label: string): ObjectValue => { if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`); return value as ObjectValue; };
const text = (value: unknown, label: string): string => { if (typeof value !== 'string' || value.length === 0) throw new Error(`Malformed ${label}.`); return value; };
const optionalText = (value: unknown, label: string): string => { if (value === undefined) return ''; if (typeof value !== 'string') throw new Error(`Malformed ${label}.`); return value; };
const integer = (value: unknown, label: string, zero = false): number => { if (typeof value !== 'number' || !Number.isSafeInteger(value) || (zero ? value < 0 : value <= 0)) throw new Error(`Malformed ${label}.`); return value; };
const finite = (value: unknown, label: string): number => { if (typeof value !== 'number' || !Number.isFinite(value)) throw new Error(`Malformed ${label}.`); return value; };
const bool = (value: unknown, label: string): boolean => { if (typeof value !== 'boolean') throw new Error(`Malformed ${label}.`); return value; };
const bytes = (value: string): number => new TextEncoder().encode(value).length;

const GATE_REASONS: readonly string[] = ['passed_exact_anchor', 'passed_dense_floor', 'passed_bm25f_floor', 'rejected_all_arms_weak', 'rejected_ambiguous', 'rejected_empty', ''];
const gateReason = (value: unknown, label: string): PalaceRecallGateReason => { const reason = optionalText(value, label); if (!GATE_REASONS.includes(reason)) throw new Error(`Malformed ${label}.`); return reason as PalaceRecallGateReason; };

const profile = (value: unknown, label: string): PalaceEmbeddingProfile => { const row = object(value, label); return { config_revision: integer(row.config_revision, `${label}.config_revision`, true), model: optionalText(row.model, `${label}.model`), model_digest: optionalText(row.model_digest, `${label}.model_digest`), input_scheme: optionalText(row.input_scheme, `${label}.input_scheme`), dimensions: integer(row.dimensions, `${label}.dimensions`, true) }; };
const summary = (value: unknown, label: string): PalaceMemorySummary => { const row = object(value, label); return { id: integer(row.id, `${label}.id`), subject: optionalText(row.subject, `${label}.subject`), memory_type: optionalText(row.memory_type, `${label}.memory_type`), updated_at: text(row.updated_at, `${label}.updated_at`), archived: bool(row.archived, `${label}.archived`), foundational: bool(row.foundational, `${label}.foundational`) }; };
const generation = (value: unknown, label: string): PalaceRecallGeneration => { const row = object(value, label); return { database: text(row.database, `${label}.database`), sequence: integer(row.sequence, `${label}.sequence`, true), digest: text(row.digest, `${label}.digest`) }; };

const evidence = (value: unknown, label: string): PalaceRecallEvidence | undefined => {
  if (value === undefined || value === null) return undefined;
  const row = object(value, label);
  const fields: { bm25f_score?: number; bm25f_matched_fields?: readonly string[]; dense_raw_cosine?: number; dense_cohort?: string; anchor_kind?: string } = {};
  if (row.bm25f_score !== undefined) fields.bm25f_score = finite(row.bm25f_score, `${label}.bm25f_score`);
  if (row.bm25f_matched_fields !== undefined) { const list = row.bm25f_matched_fields; if (!Array.isArray(list) || list.length > 8) throw new Error(`Malformed ${label}.bm25f_matched_fields.`); fields.bm25f_matched_fields = list.filter((item): item is string => typeof item === 'string'); }
  if (row.dense_raw_cosine !== undefined) { const cosine = finite(row.dense_raw_cosine, `${label}.dense_raw_cosine`); if (cosine < -1.000001 || cosine > 1.000001) throw new Error(`Malformed ${label}.dense_raw_cosine.`); fields.dense_raw_cosine = cosine; }
  if (row.dense_cohort !== undefined) fields.dense_cohort = optionalText(row.dense_cohort, `${label}.dense_cohort`);
  if (row.anchor_kind !== undefined) fields.anchor_kind = optionalText(row.anchor_kind, `${label}.anchor_kind`);
  return fields;
};

const degradation = (value: unknown): PalaceRecallDegradation | null => {
  if (value === undefined || value === null) return null;
  const row = object(value, 'recall.degradation');
  const arms = row.arms;
  if (!Array.isArray(arms) || arms.length > 4) throw new Error('Malformed recall.degradation.arms.');
  return { mode: text(row.mode, 'recall.degradation.mode'), arms: arms.filter((item): item is string => typeof item === 'string') };
};

const item = (value: unknown, index: number): PalaceRecallItem => {
  const label = `recall.results[${index}]`;
  const row = object(value, label);
  const scope = text(row.scope, `${label}.scope`);
  if (scope !== PALACE_RECALL_SCOPE_SINGLE && scope !== PALACE_RECALL_SCOPE_MULTI) throw new Error(`Malformed ${label}.scope.`);
  // A forwarded item must never be detachable from its warning: an item that
  // arrived without one is malformed, not merely unadorned.
  const warning = text(row.scope_warning, `${label}.scope_warning`);
  return { memory: summary(row.memory, `${label}.memory`), database: text(row.database, `${label}.database`), score: finite(row.score, `${label}.score`), rank: integer(row.rank, `${label}.rank`), scope, scope_warning: warning, gate_reason_code: gateReason(row.gate_reason_code, `${label}.gate_reason_code`), ...(evidence(row.evidence, `${label}.evidence`) ? { evidence: evidence(row.evidence, `${label}.evidence`) } : {}) };
};

const page = (value: unknown): PalaceRecallPage => {
  const row = object(value, 'Palace recall');
  const results = row.results;
  if (!Array.isArray(results) || results.length > PALACE_RECALL_MAX_LIMIT) throw new Error('Malformed recall results.');
  const generations = row.generations;
  if (!Array.isArray(generations) || generations.length > PALACE_RECALL_MAX_DATABASES) throw new Error('Malformed recall generations.');
  const count = integer(row.count, 'recall.count', true);
  const mapped = results.map((entry, index) => item(entry, index));
  if (count !== mapped.length) throw new Error('Malformed recall count.');
  const scope = text(row.scope, 'recall.scope');
  if (scope !== PALACE_RECALL_SCOPE_SINGLE && scope !== PALACE_RECALL_SCOPE_MULTI) throw new Error('Malformed recall.scope.');
  return { scope, scope_warning: optionalText(row.scope_warning, 'recall.scope_warning'), results: mapped, count, search_method: optionalText(row.search_method, 'recall.search_method'), gate_reason_code: gateReason(row.gate_reason_code, 'recall.gate_reason_code'), authority_intent: optionalText(row.authority_intent, 'recall.authority_intent'), degradation: degradation(row.degradation), profile: profile(row.profile, 'recall.profile'), generations: generations.map((entry, index) => generation(entry, `recall.generations[${index}]`)), observed_at: text(row.observed_at, 'recall.observed_at') };
};

const validArchive = (archive: PalaceRecallArchive): boolean => ['active', 'archived', 'all'].includes(archive);
const validLimit = (limit: number): boolean => Number.isSafeInteger(limit) && limit >= PALACE_RECALL_MIN_LIMIT && limit <= PALACE_RECALL_MAX_LIMIT;

export interface PalaceRecallClient {
  readonly palaceRecallSingle: (payload: PalaceRecallSingleQuery) => Promise<PalaceRecallPage>;
  readonly palaceRecallMany: (payload: PalaceRecallManyQuery) => Promise<PalaceRecallPage>;
}

export function palaceRecallRequests(request: Request): PalaceRecallClient {
  const send = (body: Record<string, unknown>): Promise<PalaceRecallPage> =>
    request('query', PALACE_RECALL_QUERY, body, [PALACE_RECALL_QUERY], PALACE_RECALL_DEADLINE_MS).then(page);
  return {
    palaceRecallSingle: (payload) => {
      const archive = payload.archive ?? 'active';
      const limit = payload.limit ?? undefined;
      if (!payload.database || !payload.query.trim() || bytes(payload.query) > PALACE_RECALL_MAX_QUERY_BYTES || !validArchive(archive) || (limit !== undefined && !validLimit(limit))) return Promise.reject(new Error('Invalid Palace recall request.'));
      return send({ action: 'single', database: payload.database, query: payload.query, archive, ...(limit === undefined ? {} : { limit }) }).then((result) => {
        if (result.scope !== PALACE_RECALL_SCOPE_SINGLE) throw new Error('A single-database recall replied with a cross-database scope.');
        if (result.results.some((entry) => entry.database !== payload.database)) throw new Error('A single-database recall replied with another database.');
        return result;
      });
    },
    palaceRecallMany: (payload) => {
      const archive = payload.archive ?? 'active';
      const limit = payload.limit ?? undefined;
      const named = new Set(payload.databases);
      if (payload.databases.length === 0 || payload.databases.length > PALACE_RECALL_MAX_DATABASES || named.size !== payload.databases.length || !payload.query.trim() || bytes(payload.query) > PALACE_RECALL_MAX_QUERY_BYTES || !validArchive(archive) || (limit !== undefined && !validLimit(limit))) return Promise.reject(new Error('Invalid Palace recall request.'));
      return send({ action: 'many', databases: [...payload.databases], query: payload.query, archive, ...(limit === undefined ? {} : { limit }) }).then((result) => {
        if (result.scope !== PALACE_RECALL_SCOPE_MULTI) throw new Error('A multi-database recall replied with a single-database scope.');
        if (result.results.some((entry) => !named.has(entry.database))) throw new Error('A multi-database recall replied with an unnamed database.');
        return result;
      });
    },
  };
}
