import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor, type PresentationState } from '../state-vocab';
import './LiveCluster.css';

export interface LiveClusterCounts {
  readonly running?: number;
  readonly holds?: number; // not shown: the waiting chip reads the host alerts badge
}

/** Unseen current-session host problems from Admin > Diagnostics; null when
 * the host's diagnostics could not be read. */
export interface HostProblemCounts { readonly errors: number; readonly warnings: number }

interface LiveClusterDisplayCounts extends LiveClusterCounts { readonly unobserved?: number; readonly as_of?: string; readonly scope?: string; readonly completeness?: string; }
export interface LiveClusterProps {
  readonly counts?: LiveClusterDisplayCounts;
  readonly workStatusError?: string | null;
  readonly onRetryWorkStatus?: () => void;
  /** The host alerts badge's waiting_count, the one fact the Board card and tab badge show; undefined while stale or unobserved. */
  readonly waiting?: number;
  /** True when dispatch has stopped at a ceiling; the waiting chip then reads as a stop and no count conveys it. */
  readonly ceilingStopped?: boolean;
  readonly problems?: HostProblemCounts | null;
  /** Why problems is null: the host diagnostics read error, when one is known. */
  readonly problemsError?: string | null;
  readonly onOpenDiagnostics?: () => void;
  /** Running and hold counts open the Board, where the work and the holds inbox live. */
  readonly onOpenBoard?: () => void;
}
interface ChipProps { readonly count?: number | string; readonly state: PresentationState; readonly className: string; readonly word?: string; /** What the number counts, in words, for the accessible name and the tooltip. */ readonly counts: string; readonly onOpen?: () => void; }

function ClusterChip({ count, state, className, word = state.word, counts, onOpen }: ChipProps) {
  const label = count === undefined ? `${counts}: count unavailable` : typeof count === 'string' ? counts : `${count} ${counts}`;
  const body = <>
    <StatusIndicator state={state} inheritColor showWord={false} />
    <span className="gormlinLiveCluster__count">{count ?? 'unread'}</span>
    <span className="gormlinLiveCluster__word">{word}</span>
  </>;
  if (!onOpen) return <div className={`gormlinLiveCluster__chip ${className}`} role="group" aria-label={label} title={label}>{body}</div>;
  return <button type="button" className={`gormlinLiveCluster__chip gormlinLiveCluster__chip--action ${className}`} aria-label={`${label}. Opens the Board.`} title={`${label}. Opens the Board.`} onClick={onOpen}>{body}</button>;
}

const plural = (count: number, one: string, many: string) => (count === 1 ? one : many);

/** Errors first; warnings (logged degradations) show when nothing failed. */
function problemsUnreadLabel(error?: string | null) {
  const cause = error?.trim().replace(/[.\s]+$/, '');
  return cause ? `Host problem count unavailable: ${cause}. Open Diagnostics.` : 'Host problem count not read yet. Open Diagnostics.';
}

function ProblemChip({ problems, error, onOpen }: { readonly problems?: HostProblemCounts | null; readonly error?: string | null; readonly onOpen?: () => void }) {
  const known = problems !== undefined && problems !== null;
  const errors = problems?.errors ?? 0;
  const warnings = problems?.warnings ?? 0;
  const [state, className, count, word] = !known
    ? [error ? stateFor('failed') : stateFor('loading'), 'gormlinLiveCluster__chip--neutral', undefined, 'errors'] as const
    : errors > 0 ? [stateFor('failed'), 'gormlinLiveCluster__chip--failed', errors, plural(errors, 'error', 'errors')] as const
      : warnings > 0 ? [stateFor('temporarily-degraded'), 'gormlinLiveCluster__chip--holding', warnings, plural(warnings, 'warning', 'warnings')] as const
        : [stateFor('healthy'), 'gormlinLiveCluster__chip--neutral', 0, 'errors'] as const;
  const label = !known ? problemsUnreadLabel(error)
    : `${errors} ${plural(errors, 'host error', 'host errors')} and ${warnings} ${plural(warnings, 'warning', 'warnings')} not yet seen. Open Diagnostics.`;
  const body = <>
    <StatusIndicator state={state} inheritColor showWord={false} />
    <span className="gormlinLiveCluster__count">{count ?? 'unread'}</span>
    <span className="gormlinLiveCluster__word">{word}</span>
    {errors > 0 && warnings > 0 ? <span className="gormlinLiveCluster__extra">+{warnings} warn</span> : null}
  </>;
  if (!onOpen) return <div className={`gormlinLiveCluster__chip ${className}`} role="group" aria-label={label} title={label}>{body}</div>;
  return <button type="button" className={`gormlinLiveCluster__chip gormlinLiveCluster__chip--action ${className}`} aria-label={label} title={label} onClick={onOpen}>{body}</button>;
}

export function LiveCluster({ counts, workStatusError, onRetryWorkStatus, waiting, ceilingStopped, problems, problemsError, onOpenDiagnostics, onOpenBoard }: LiveClusterProps) {
  return (
    <div className="gormlinLiveCluster" role="group" aria-label={counts?.scope === 'host-active-work' ? `Host work items observed, as of ${counts.as_of ?? 'not reported'}` : 'Host work counts unavailable'}>
      {workStatusError ? <button type="button" className="gormlinLiveCluster__chip gormlinLiveCluster__chip--action gormlinLiveCluster__chip--unobserved"
        aria-label={`${workStatusError} Retry live work status.`} title={workStatusError} onClick={onRetryWorkStatus}>
        <StatusIndicator state={stateFor('temporarily-degraded')} inheritColor showWord={false} />
        <span role="status">Work unavailable</span><span>Retry</span>
      </button> : <ClusterChip count={counts?.running} state={stateFor('running')} word="running" counts="work items running now" className="gormlinLiveCluster__chip--running" onOpen={onOpenBoard} />}
      {ceilingStopped === true
        ? <ClusterChip count="!" state={stateFor('failed')} word="stopped" counts="dispatch stopped at a ceiling" className="gormlinLiveCluster__chip--failed" onOpen={onOpenBoard} />
        : <ClusterChip count={waiting} state={stateFor('holding')} word="waiting on you" counts="items waiting on your ruling" className="gormlinLiveCluster__chip--holding" onOpen={onOpenBoard} />}
      <ProblemChip problems={problems} error={problemsError} onOpen={onOpenDiagnostics} />
    </div>
  );
}

export default LiveCluster;
