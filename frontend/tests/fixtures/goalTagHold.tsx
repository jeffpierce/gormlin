// Entry for tests/goal-tag-hold.test.mjs: the real "Add to goal." control, with
// React's hooks served by tests/fixtures/hookHarness.ts so a goal choice can be
// clicked without a DOM. src/jobs/goalTagSession.ts (the per-client hold registry)
// was deleted by 71a76a4d6, so nothing here reserves, caps or finishes a hold.
import type { HostClient } from '../../src/bridge/client';
import { failure } from '../../src/bridge/clientTypes';
import { JobGoalTag } from '../../src/jobs/JobGoalTag';

export { renderHook } from './hookHarness';

/** Exactly what bridge/client.ts rejects with for a refused request (client.ts:160-169): a structured BridgeFailure,
 * built by the same helper, not a JS Error. `message` is the host's own words for the refusal. */
export const bridgeFailure = (code: string, message: string) => failure(code, 'gormlin.bridge.error.v1', 'correlation-refused', message);

/** Runs the component as a plain function so the harness owns its hooks. */
export function goalTag(client: HostClient | undefined, jobId: string, running: boolean) {
  return JobGoalTag({ client, jobId, running });
}
