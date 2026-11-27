// Entry for tests/goal-tag-hold.test.mjs: the real "Add to goal." control, with
// React's hooks served by tests/fixtures/hookHarness.ts so a goal choice can be
// clicked without a DOM. src/jobs/goalTagSession.ts (the per-client hold registry)
// was deleted by 71a76a4d6, so nothing here reserves, caps or finishes a hold.
//
// The refusal tests do not invent an Error to throw: they run the page's own host
// client (src/bridge/client.ts) over a transport the test drives, so a reply goes
// through parseInbound, the pending request's bridge-error branch and
// pendingRequests.settle exactly as it does when the host answers.
import { createHostClient, type HostClient } from '../../src/bridge/client';
import { Schema } from '../../src/bridge/schemaNames';
import { SchemaJobsGoalChoices, SchemaJobsGoalTag } from '../../src/bridge/generated/jobs.gen';
import type { JobGoalChoice, JobGoalChoices } from '../../src/bridge/generated/jobs.gen';
import { SchemaUIEvent } from '../../src/bridge/generated/uiEvent.gen';
import type { FlatEnvelope, Transport } from '../../src/bridge/transport';
import { JobGoalTag } from '../../src/jobs/JobGoalTag';

export { renderHook } from './hookHarness';
export { Schema, SchemaJobsGoalChoices, SchemaJobsGoalTag, SchemaUIEvent };

/** Runs the component as a plain function so the harness owns its hooks. */
export function goalTag(client: HostClient | undefined, jobId: string, running: boolean) {
  return JobGoalTag({ client, jobId, running });
}

/** A seam.TypedError's words, composed the way Go composes them: `CODE: message`
 * (internal/seam/errors.go:148). The jobs route sends that whole err.Error() as the
 * bridge error's message (internal/bridge/route_jobs.go:60), so this is what the
 * page reads, not the bare prose. */
export const seamMessage = (code: string, message: string): string => `${code}: ${message}`;

export interface GoalHost {
  /** The page's real host client, with the picker read bounded by the test's deadline. */
  readonly client: HostClient;
  /** Every envelope the page sent, in order. */
  readonly sent: readonly FlatEnvelope[];
  /** Answer the request in `env` with a reply on its own schema (the receipt path). */
  reply(env: FlatEnvelope, payload: unknown): void;
  /** Answer the request in `env` with the host's typed refusal, shaped as the bridge
   * sends one (internal/bridge/envelope.go, ErrorReplyCause, schema gormlin.bridge.error.v1).
   * ERR-JOB-CONFLICT is the host's revision-conflict refusal (internal/bridge/refusal_cause_map.go:41). */
  refuse(env: FlatEnvelope, code: string, message: string): void;
  /** The gormlin.ui.event.v1 payloads the page sent, in order (src/bridge/uiEventClient.ts). */
  uiEvents(): readonly Record<string, unknown>[];
}

/** The page's real host client over a transport this test drives. `goals` answers the
 * picker read; leaving it out leaves the read unanswered so the client's own reply
 * deadline fires. `deadlineMs` is the same request jobsClient.ts sends with 30_000 ms
 * (src/bridge/jobsClient.ts:65); only a host that never answers can see the difference. */
export function goalHost(options: { readonly goals?: readonly JobGoalChoice[]; readonly deadlineMs?: number } = {}): GoalHost {
  const sent: FlatEnvelope[] = [];
  const listeners = new Set<(env: FlatEnvelope) => void>();
  const hear = (env: FlatEnvelope, schema_version: string, payload: unknown): void => {
    const inbound: FlatEnvelope = { kind: 'reply', schema_version, correlation_id: env.correlation_id, payload };
    queueMicrotask(() => { listeners.forEach((listener) => listener(inbound)); });
  };
  const transport: Transport = {
    state: () => ({ state: 'host', post: () => undefined }),
    subscribe: (listener) => { listeners.add(listener); return () => { listeners.delete(listener); }; },
    send: (env) => {
      sent.push(env);
      // The page's own UI sink acks every event (src/bridge/uiEventClient.ts:35); the picker
      // answers only when the test said which goals exist.
      if (env.schema_version === SchemaUIEvent) hear(env, SchemaUIEvent, {});
      else if (env.schema_version === SchemaJobsGoalChoices && options.goals !== undefined) hear(env, SchemaJobsGoalChoices, { goals: options.goals });
      return { ok: true };
    },
  };
  const client = createHostClient({ transport });
  return {
    client: { ...client, jobsGoalChoices: () => client.request('query', SchemaJobsGoalChoices, {}, [SchemaJobsGoalChoices],
      options.deadlineMs ?? 30_000) as Promise<JobGoalChoices> },
    sent,
    reply: (env, payload) => { hear(env, env.schema_version, payload); },
    refuse: (env, code, message) => { hear(env, Schema.BridgeError, { code, message, cause_type: 'revision-conflict' }); },
    uiEvents: () => sent.filter((env) => env.schema_version === SchemaUIEvent)
      .map((env) => env.payload as Record<string, unknown>),
  };
}
