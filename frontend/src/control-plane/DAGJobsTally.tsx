import type { DAGTaskCounts } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { count, type StateTone } from './DAGJobsShared';

export interface DAGJobsTallyProps { readonly progress?: DAGTaskCounts }

/** The supplied five-state summary, with factual exceptional buckets retained. A zero count is drawn neutral. */
export function DAGJobsTally({ progress }: DAGJobsTallyProps) {
  // A count the host did not send is left out, not drawn as "not read"; cancelled and interrupted show only when non-zero.
  const all: ReadonlyArray<readonly [string, number | undefined, PresentationState, StateTone]> = [
    ['running', progress?.active, stateFor('running'), 'running'],
    ['completed', progress?.completed, stateFor('completed'), 'completed'],
    ['holding', progress?.held, stateFor('holding'), 'holding'],
    ['failed', progress?.failed, stateFor('failed'), 'failed'],
    ['pending', progress?.pending, stateFor('pending'), 'neutral'],
    ...(progress?.cancelled ? [['cancelled', progress.cancelled, stateFor('cancelled'), 'neutral'] as const] : []),
    ...(progress?.interrupted ? [['interrupted', progress.interrupted, stateFor('interrupted'), 'holding'] as const] : []),
  ];
  const items = all.filter(([, value]) => value !== undefined);
  if (items.length === 0) return null;
  const completeCounts = `Task counts: ${items.map(([label, value]) => `${label} ${count(value)}`).join(', ')}.`;
  return <div className="dagJobs__tally" role="group" aria-label={completeCounts}>
    {items.map(([label, value, state, tone]) => {
      const zero = value === 0;
      return <span className="dagJobs__tallyItem" key={label} data-tone={zero ? 'neutral' : tone}><StatusIndicator state={zero ? stateFor('pending') : state} showWord={false} />{count(value)} {label}</span>;
    })}
  </div>;
}

export default DAGJobsTally;
