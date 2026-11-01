import type { DAGLogEntry, DAGOutcome, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/dagWire';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type StateKind } from '../state-vocab';

const canonicalOutcomes: readonly DAGOutcome[] = ['completed', 'failed', 'cancelled', 'held', 'interrupted'];
const isOutcome = (value: string | undefined): value is DAGOutcome => canonicalOutcomes.some((outcome) => outcome === value);
interface Presentation { readonly verb: string; readonly state: StateKind }
const outcomePresentation = (outcome: DAGOutcome): Presentation => outcome === 'completed' ? { verb: 'complete', state: 'completed' }
  : outcome === 'failed' ? { verb: 'failed', state: 'failed' }
    : outcome === 'cancelled' ? { verb: 'canceled', state: 'cancelled' }
      : outcome === 'held' ? { verb: 'held', state: 'holding' }
        : { verb: 'interrupted', state: 'failed' };
const neutral = (verb: string): Presentation => ({ verb, state: 'unknown' });
const presentationFor = (log: DAGLogEntry): Presentation => {
  switch (log.event) {
    case 'run_created': return { verb: 'created', state: 'pending' };
    case 'task_ready': return { verb: 'ready', state: 'pending' };
    case 'attempt_admitted': return { verb: 'admitted', state: 'pending' };
    case 'attempt_reconciled': return isOutcome(log.outcome) ? outcomePresentation(log.outcome) : isOutcome(log.reason) ? outcomePresentation(log.reason) : neutral('updated');
    case 'task_held':
    case 'worker_hold_open': return { verb: 'held', state: 'holding' };
    case 'worker_hold_ruled': return { verb: 'ruled', state: 'pending' };
    case 'worker_hold_released': return { verb: 'released', state: 'pending' };
    case 'worker_hold_settled': return isOutcome(log.reason) ? outcomePresentation(log.reason) : neutral('settled');
    case 'cancel_requested':
    case 'run_stop_requested':
    case 'worker_hold_cancel_requested': return { verb: 'stopping', state: 'pending' };
    case 'cancel_response': return neutral('responded');
    default: return neutral('updated');
  }
};
const formatTime = (value: string): string => {
  const parsed = Date.parse(value);
  return Number.isNaN(parsed) ? value : new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', hour12: true }).format(new Date(parsed));
};

export interface TeamsMachineRowProps {
  readonly log: DAGLogEntry;
  readonly run: DAGRunSnapshot;
  readonly task?: DAGTaskSnapshot;
  readonly agentDisplayName: (id: string) => string;
}

export function TeamsMachineRow({ log, run, task, agentDisplayName }: TeamsMachineRowProps) {
  const targetId = task?.spec.standing_agent_id ?? run.parent.standing_agent_id;
  const target = agentDisplayName(targetId);
  const detail = task?.spec.title ?? run.title;
  const presentation = presentationFor(log);
  const status = stateFor(presentation.state);
  const missingReconciledOutcome = log.event === 'attempt_reconciled' && !isOutcome(log.outcome) && !isOutcome(log.reason);
  return <article className={`teamsStream__event teamsStream__event--${presentation.state}`}>
    <StatusIndicator state={status} showWord={false} /><span className="teamsStream__source" title="Dag Engine">Dag Engine</span>
    <svg className="teamsStream__arrow" width="12" height="12" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true"><path d="M2 7h9M8 4l3 3-3 3" /></svg>
    <span className="teamsStream__target" title={target}>{target}</span><strong style={{ color: status.colorToken }}>{presentation.verb}</strong><span className="teamsStream__detail" title={detail}>{detail}</span>
    <time dateTime={log.created_at} title={log.created_at}>{formatTime(log.created_at)}</time>
    <details><summary aria-label={`Raw event ${log.sequence}`}><svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true"><path d="M4.2 2.4L8 6l-3.8 3.6" /></svg></summary><div className="teamsStream__eventDetails">{missingReconciledOutcome && <p>Historical outcome is unavailable in this retained log.</p>}<pre>{JSON.stringify(log, null, 2)}</pre></div></details>
  </article>;
}

