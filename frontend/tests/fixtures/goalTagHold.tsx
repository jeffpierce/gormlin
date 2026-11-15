import { renderToStaticMarkup } from 'react-dom/server';
import type { HostClient } from '../../src/bridge/client';
import { JobGoalTag } from '../../src/jobs/JobGoalTag';
export { findGoalTagHold, finishGoalTag, goalTagCapacity, goalTagDefinitelyRefused, readGoalTagHolds, reserveGoalTag, subscribeGoalTagHolds } from '../../src/jobs/goalTagSession';

export function renderHeldGoalTag(client: HostClient) {
  return renderToStaticMarkup(<JobGoalTag client={client} jobId="run-1" running />);
}
