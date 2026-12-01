import { useEffect, useRef } from 'react';
import { CodedMessage } from '../shell/CodedMessage';
import { useAnnouncer } from '../shell/useAnnouncer';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { RunArtifactAgentAttribution } from '../bridge/generated/review.gen';
import { getFocusRingProps } from '../primitives/focus';
import '../primitives/target-size/target-size.css';
import './DAGJobsArtifacts.css';

export type DAGJobsArtifactGroupKind = 'uncommitted' | 'committed' | 'outside_repo' | 'evidence';
export type DAGJobsArtifactState =
  | { readonly kind: 'uncommitted' }
  | { readonly kind: 'committed'; readonly shortCommit: string }
  | { readonly kind: 'outside_by_design' }
  | { readonly kind: 'command_exit'; readonly exitCode: number }
  | { readonly kind: 'deleted' };

export interface DAGJobsArtifactRow {
  readonly id: string;
  readonly path: string;
  readonly repository?: string;
  readonly kind: 'code' | 'document' | 'log';
  readonly agentName?: string;
  readonly agentAttributions?: readonly RunArtifactAgentAttribution[];
  readonly state?: DAGJobsArtifactState;
  readonly action?: 'diff' | 'open';
  /** The host offers the revert of the landed change this committed file came from. */
  readonly revert?: true;
}

export interface DAGJobsArtifactGroup {
  readonly kind: DAGJobsArtifactGroupKind;
  readonly rows: readonly DAGJobsArtifactRow[];
}

export interface DAGJobsArtifactsModel {
  readonly runId: string;
  readonly observedAt: string;
  readonly fileCount?: number;
  readonly uncommittedCount?: number;
  /** One short line per catalog source the host could not read, or reason it left files out. */
  readonly issues: readonly string[];
  /** Groups whose rows may be short because of those issues. */
  readonly incompleteGroups: readonly DAGJobsArtifactGroupKind[];
  readonly groups: readonly DAGJobsArtifactGroup[];
}

export interface DAGJobsArtifactsProps {
  readonly model: DAGJobsArtifactsModel;
  readonly canReviewAll?: boolean;
  readonly reviewAllPending?: boolean;
  readonly reviewAllError?: string;
  readonly onReviewAll?: () => void;
  readonly onDiff?: (rowID: string) => void;
  readonly onOpen?: (rowID: string) => void;
  readonly onRevert?: (rowID: string) => void;
  readonly reverting?: (rowID: string) => boolean;
}

const groups: Record<DAGJobsArtifactGroupKind, { readonly label: string; readonly note: string }> = {
  uncommitted: { label: 'UNCOMMITTED IN YOUR WORKING TREE', note: 'needs a decision before this DAG lands' },
  committed: { label: 'COMMITTED THIS RUN', note: 'already landed \u2014 nothing to decide' },
  outside_repo: { label: 'OUTSIDE THE REPO', note: 'kept out of the tree on purpose; cancel and revert do not reach these' },
  evidence: { label: 'LOGS & TRANSCRIPTS', note: 'evidence only \u2014 nothing to decide' },
};

/** A group is drawn only with files in it (or, for uncommitted work, when the host counted some). Parts of the
 * catalog the host could not read are not drawn: they go to the log once, and the list is read again on its own. */
function groupHeading(group: DAGJobsArtifactGroup): { readonly label: string; readonly note: string } {
  if (group.kind === 'committed' && group.rows.some((row) => row.state?.kind !== 'committed')) return { label: groups.committed.label, note: '' };
  return groups[group.kind];
}

export function DAGJobsArtifacts({ model, canReviewAll, reviewAllPending, reviewAllError, onReviewAll, onDiff, onOpen, onRevert, reverting }: DAGJobsArtifactsProps) {
  // Review as one change is offered only when it can be used; a disabled button with a reason is not drawn.
  const reviewShown = (canReviewAll === true && onReviewAll !== undefined) || reviewAllPending === true;
  const { announce } = useAnnouncer();
  const issueKey = model.issues.join('\n');
  useEffect(() => {
    if (issueKey) reportActiveUIEvent({ level: 'warn', event: 'jobs.artifacts.partial_read', surface: 'jobs', cause: issueKey, fields: { run_id: model.runId, groups: model.incompleteGroups.join(',') } });
  }, [issueKey, model.runId]);
  // Rows that appeared since the last read of this run are announced once, politely. The first read of a run is silent.
  const seen = useRef<{ readonly runId: string; readonly ids: ReadonlySet<string> } | null>(null);
  useEffect(() => {
    const ids = model.groups.flatMap((group) => group.rows.map((row) => row.id));
    const previous = seen.current;
    seen.current = { runId: model.runId, ids: new Set(ids) };
    if (previous === null || previous.runId !== model.runId) return;
    const landed = ids.filter((id) => !previous.ids.has(id)).length;
    if (landed > 0) announce('polite', landed === 1 ? 'An artifact landed.' : `${landed} artifacts landed.`);
  }, [model, announce]);
  const shownGroups = model.groups.filter((group) => group.rows.length > 0 || (group.kind === 'uncommitted' && (model.uncommittedCount ?? 0) > 0));
  // A run with no artifacts draws no artifacts panel.
  if (shownGroups.length === 0 && !reviewShown && !reviewAllError) return null;
  return <section className="dagArtifacts" aria-label="Run artifacts">
    <header className="dagArtifacts__header">
      <h3>ARTIFACTS</h3>
      {model.fileCount !== undefined && model.fileCount > 0 && <span className="dagArtifacts__count">{model.fileCount} {model.fileCount === 1 ? 'file' : 'files'}</span>}
      {model.uncommittedCount !== undefined && model.uncommittedCount > 0 && <span className="dagArtifacts__uncommitted"><i aria-hidden="true" /><span>{model.uncommittedCount} uncommitted in your tree</span></span>}
      <div className="dagArtifacts__spacer" />
      {!reviewAllPending && reviewAllError && <span className="dagArtifacts__reviewStatus" data-failed="true" role="alert"><CodedMessage text={reviewAllError} /></span>}
      {reviewShown && <button {...getFocusRingProps('dagArtifacts__review target-size')} type="button" disabled={reviewAllPending === true} onClick={onReviewAll}>{reviewAllPending ? 'Preparing the review…' : 'Review as one change'}</button>}
    </header>
    <div className="dagArtifacts__list">{shownGroups.map((group, index) => {
      const heading = groupHeading(group);
      return <section className="dagArtifacts__group" data-group={group.kind} aria-label={heading.label} key={`${group.kind}:${index}`}>
        <header className="dagArtifacts__groupHeader"><i aria-hidden="true" /><span className="dagArtifacts__groupLabel">{heading.label}</span>{heading.note && <span className="dagArtifacts__groupNote">{heading.note}</span>}</header>
        <div role="list">{group.rows.map((row) => <ArtifactRow key={row.id} row={row} onDiff={onDiff} onOpen={onOpen} onRevert={onRevert} reverting={reverting?.(row.id) === true} />)}</div>
      </section>;
    })}</div>
  </section>;
}

function ArtifactRow({ row, onDiff, onOpen, onRevert, reverting }: Pick<DAGJobsArtifactsProps, 'onDiff' | 'onOpen' | 'onRevert'> & { readonly row: DAGJobsArtifactRow; readonly reverting: boolean }) {
  const separator = Math.max(row.path.lastIndexOf('/'), row.path.lastIndexOf('\\')) + 1;
  const action = row.action === 'diff' ? onDiff : row.action === 'open' ? onOpen : undefined;
  const actionLabel = row.action === 'diff' ? 'Diff' : 'Open';
  const qualifiedPath = `${row.repository ? `${row.repository} · ` : ''}${row.path}`;
  return <div className="dagArtifacts__row" role="listitem">
    <span className="dagArtifacts__icon"><ArtifactIcon kind={row.kind} /></span>
    <span className="dagArtifacts__path" title={qualifiedPath}><span>{row.path.slice(0, separator)}</span>{row.path.slice(separator)}</span>
    <ArtifactAttribution attributions={row.agentAttributions} legacyName={row.agentName} />
    <span className="dagArtifacts__stateColumn">{row.state && <ArtifactState state={row.state} />}</span>
    <span className="dagArtifacts__actions">{row.action && <button {...getFocusRingProps('dagArtifacts__action target-size')} type="button" disabled={!action} onClick={() => action?.(row.id)} aria-label={`${actionLabel} ${qualifiedPath}`}>{actionLabel}</button>}
      {row.revert && <button {...getFocusRingProps('dagArtifacts__action target-size')} type="button" disabled={!onRevert || reverting} onClick={() => onRevert?.(row.id)}
        title="Reverts the whole change this file landed with" aria-label={`Revert the change that committed ${qualifiedPath}`}>{reverting ? 'Reverting…' : 'Revert'}</button>}</span>
  </div>;
}

/** The agents named for a file; the host's source records behind each name stay in the log, not on screen. */
function ArtifactAttribution({ attributions = [], legacyName }: { readonly attributions?: readonly RunArtifactAgentAttribution[]; readonly legacyName?: string }) {
  const names = attributions.map((item) => item.display_name).filter((name): name is string => Boolean(name));
  if (names.length === 0 && legacyName) names.push(legacyName);
  const label = names.length === 0 ? '—' : names.join(', ');
  return <div className="dagArtifacts__agent"><span>{label}</span></div>;
}

function ArtifactState({ state }: { readonly state: DAGJobsArtifactState }) {
  const label = state.kind === 'uncommitted' ? 'uncommitted'
    : state.kind === 'committed' ? `commit ${state.shortCommit}`
      : state.kind === 'outside_by_design' ? 'by design' : state.kind === 'deleted' ? 'Source deleted' : `exit ${state.exitCode}`;
  return <span className="dagArtifacts__state" data-state={state.kind} data-failed={state.kind === 'command_exit' && state.exitCode !== 0 ? 'true' : undefined}><span>{label}</span></span>;
}

function ArtifactIcon({ kind }: { readonly kind: DAGJobsArtifactRow['kind'] }) {
  return <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" aria-hidden="true">
    {kind === 'code' ? <path d="M6.4 5.4L3.4 9l3 3.6M11.6 5.4L14.6 9l-3 3.6" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
      : kind === 'log' ? <path d="M3.4 3.6h11.2M3.4 7.2h8.4M3.4 10.8h9.8M3.4 14.4h5.6" strokeWidth="1.4" strokeLinecap="round" />
        : <><path d="M4.2 2.6h6l3.6 3.6v9.2H4.2z" strokeWidth="1.3" strokeLinejoin="round" /><path d="M10 2.6v3.8h3.8" strokeWidth="1.3" strokeLinejoin="round" /></>}
  </svg>;
}
