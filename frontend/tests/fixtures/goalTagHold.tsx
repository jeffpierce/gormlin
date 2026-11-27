// Entry for tests/goal-tag-hold.test.mjs: the real "Add to goal." control, with
// React's hooks served by tests/fixtures/hookHarness.ts so a goal choice can be
// clicked without a DOM. src/jobs/goalTagSession.ts (the per-client hold registry)
// was deleted by 71a76a4d6, so nothing here reserves, caps or finishes a hold.
import type { HostClient } from '../../src/bridge/client';
import { JobGoalTag } from '../../src/jobs/JobGoalTag';

export { renderHook } from './hookHarness';

/** Runs the component as a plain function so the harness owns its hooks. */
export function goalTag(client: HostClient | undefined, jobId: string, running: boolean) {
  return JobGoalTag({ client, jobId, running });
}
