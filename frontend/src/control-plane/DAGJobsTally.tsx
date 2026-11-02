import type { DAGTaskCounts } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { count } from './DAGJobsShared';

export interface DAGJobsTallyProps { readonly progress?: DAGTaskCounts }

/** The supplied five-state summary, with factual exceptional buckets retained. */
export function DAGJobsTally({ progress }: DAGJobsTallyProps) {
  const items: ReadonlyArray<readonly [string, number | undefined, PresentationState]> = [
    ['running', progress?.active, stateFor('running')],
    ['completed', progress?.completed, stateFor('completed')],
    ['holding', progress?.held, stateFor('holding')],
    ['failed', progress?.failed, stateFor('failed')],
    ['pending', progress?.pending, stateFor('pending')],
    ...(progress && (progress.cancelled !== 0 || progress.cancelled === undefined) ? [['cancelled', progress.cancelled, stateFor('cancelled')] as const] : []),
    ...(progress && (progress.interrupted !== 0 || progress.interrupted === undefined) ? [['interrupted', progress.interrupted, stateFor('failed')] as const] : []),
  ];
  const completeCounts = `Task counts: running ${count(progress?.active)}, completed ${count(progress?.completed)}, holding ${count(progress?.held)}, failed ${count(progress?.failed)}, pending ${count(progress?.pending)}, cancelled ${count(progress?.cancelled)}, interrupted ${count(progress?.interrupted)}.`;
  return <div className="dagJobs__tally" role="group" aria-label={completeCounts}>
    {items.map(([label, value, state]) => <span className="dagJobs__tallyItem" key={label}><StatusIndicator state={state} showWord={false} />{count(value)} {label}</span>)}
  </div>;
}

export default DAGJobsTally;
