import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type { DAGAgentSummary, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { avatarInitials } from '../control-plane/TeamsAvatar';
import type { ReviewModel } from './useReview';
import { isRunSetReview } from '../bridge/reviewProposal';
import { canApproveReview, canRevertReview, reviewFileKey, reviewManifest } from './reviewManifest';
import { ReviewLeftLine } from './ReviewLeftLine';
import { ReviewDiffFile } from './ReviewDiffFile';
import { readReviewDiffRows } from './reviewReadProjection';
import { ReviewRecoveryPanel } from './ReviewRecoveryPanel';
import { ReviewRejectButton } from './ReviewRejectButton';
import { ReviewRevertButton } from './ReviewRevertButton';
import { ReviewCancelLandingButton } from './ReviewCancelLandingButton';
import { ReviewFeedbackButton } from './ReviewFeedbackButton';
import { ReviewFeedbackOutcome } from './ReviewFeedbackOutcome';
import { useReviewPaneReports } from './useReviewPaneReports';
import { useReviewHistoryLoading } from '../bridge/reviewLoading';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import './review.css';

/**
 * The review projection names the agent and the task itself, so a retained
 * proposal from a run the control plane is not displaying is still attributed.
 * The run projection remains a fallback for a proposal published before those
 * names were on the wire. Attribution never derives a name from an opaque
 * identity: with no observed name the line names no agent.
 */
export interface ReviewAttributionProjection {
  readonly agents?: readonly DAGAgentSummary[];
  readonly tasks?: readonly DAGTaskSnapshot[];
}

/** `onSelectRetained` is accepted from callers; the pane no longer lists saved requests, which are sent again on their own. */
export function ReviewPane({ model, embedded = false, projection, emptyState }: { readonly model: ReviewModel; readonly embedded?: boolean; readonly projection?: ReviewAttributionProjection; readonly onSelectRetained?: (runId: string, proposalId: string) => void;
  /** Shown in place of "No change to review." while no change is pending (the Board slot puts the artifact here). */
  readonly emptyState?: ReactNode }) {
  const { proposal, diffs, loading } = model;
  const historyLoading = useReviewHistoryLoading();
  const scroll = useRef<HTMLDivElement>(null);
  const files = useRef(new Map<string, HTMLElement>());
  const activeScope = useRef('');
  const [activeFile, setActiveFile] = useState('');
  const proposalScope = proposal?.proposal_id ?? '';
  const manifest = proposal ? reviewManifest(proposal) : [];
  const scopedActiveFile = proposalScope === activeScope.current && manifest.some((file) => reviewFileKey(file) === activeFile) ? activeFile : '';
  useEffect(() => { if (activeScope.current !== proposalScope) { activeScope.current = proposalScope; setActiveFile(''); } }, [proposalScope]);
  const focusedRequest = useRef('');
  /** Keep file navigation inside the unified-diff scroller; scrollIntoView can move Board ancestors. */
  const scrollDiffToFile = (key: string) => {
    const container = scroll.current, target = files.current.get(key);
    if (container && target) container.scrollTop += target.getBoundingClientRect().top - container.getBoundingClientRect().top;
  };
  useEffect(() => {
    const requested = model.requestedFile;
    if (!proposal || !requested) return;
    const key = reviewFileKey(requested);
    const request = JSON.stringify([proposalScope, proposal.revision, proposal.digest, requested.sequence ?? null, requested.location_id ?? null, requested.path]);
    if (!manifest.some((file) => reviewFileKey(file) === key)) return;
    setActiveFile(key);
    if (focusedRequest.current === request || !diffs.has(key)) return;
    const container = scroll.current, target = files.current.get(key);
    if (!container || !target) return;
    let frame: number | undefined, cancelled = false;
    const scrollWhenReady = () => {
      if (cancelled || focusedRequest.current === request || container.clientHeight <= 0 || !container.getClientRects().length || !target.isConnected) return;
      if (frame !== undefined) return;
      frame = requestAnimationFrame(() => {
        frame = undefined;
        if (cancelled || focusedRequest.current === request || container.clientHeight <= 0 || !target.isConnected) return;
        scrollDiffToFile(key);
        focusedRequest.current = request;
        observer.disconnect();
      });
    };
    const observer = new ResizeObserver(scrollWhenReady);
    observer.observe(container);
    scrollWhenReady();
    return () => { cancelled = true; observer.disconnect(); if (frame !== undefined) cancelAnimationFrame(frame); };
  }, [proposalScope, proposal?.revision, proposal?.digest, model.requestedFile?.sequence, model.requestedFile?.path, model.requestedFile?.location_id, diffs]);
  // A change that finishes takes its focused button with it; focus then waits on the pane instead of falling to the page.
  // Only focus that was lost inside this window is placed: a window or browser page that holds focus keeps it.
  const notice = model.leftNotice;
  const keepFocus = useCallback((element: HTMLElement | null) => { if (element && notice && document.hasFocus() && document.activeElement === document.body) element.focus({ preventScroll: true }); }, [notice]);
  // Read failures are not drawn: they are logged once per cause and repaired on the next push (useReview).
  useReviewPaneReports(proposal?.run_id ?? '', model.selected, model.readError, model.olderProposalsError, model.journal.storageError);
  // With no change to show: in the chat nothing; in the Board one plain line once the list was read, after a
  // finished change's one-line notice. A failed action is still said.
  if (!proposal) {
    if (embedded && !notice && !model.actionError) return null;
    return <section ref={keepFocus} tabIndex={-1} className={`reviewPane reviewPane--empty${embedded ? ' reviewPane--embedded' : ''}`} aria-label="Changeset review" aria-busy={loading}>
      <ReviewLeftLine notice={notice} />
      {model.actionError ? <p role="alert"><CodedMessage text={model.actionError} /></p> : historyLoading ? <p role="status">Loading review history...</p> : !embedded && !loading && emptyState === undefined && <p>No change to review.</p>}
      {!embedded && emptyState !== undefined && <div className="reviewPane__artifact">{emptyState}</div>}
    </section>;
  }
  const added = manifest.reduce((sum, file) => sum + file.added, 0);
  const removed = manifest.reduce((sum, file) => sum + file.removed, 0);
  const firstFile = manifest[0];
  const aggregate = isRunSetReview(proposal);
  const partial = proposal.state === 'partially_landed' || proposal.state === 'partially_reverted';
  const recovering = ['failed', 'interrupted', 'revert_interrupted', 'partially_landed', 'partially_reverted'].includes(proposal.state);
  const replacement = model.proposals.find((item) => item.supersedes_proposal_id === proposal.proposal_id);
  const feedback = model.actions.find((item) => item.action === 'request_changes')?.feedback;
  // The host query owns the rejection outcome; only the matching local request carries its optional reason.
  const rejectedAction = proposal.state === 'rejected' ? model.actions.find((item) => item.action === 'reject' && item.state === 'rejected') : undefined;
  const rejectionReason = rejectedAction === undefined ? undefined
    : model.journal.entries.find((entry) => entry.command.command_id === rejectedAction.command_id)?.command.reason;
  const jump = (path: string) => { setActiveFile(path); scrollDiffToFile(path); };
  const agentName = proposal.agent_display_name
    || projection?.agents?.find((agent) => agent.standing_agent_id === proposal.standing_agent_id)?.display_name || '';
  const taskTitle = proposal.task_title
    || projection?.tasks?.find((task) => task.task_id === proposal.task_id)?.spec.title || '';
  const author = agentName;
  // The embedded (Board) view shows one file's diff at a time; the index chips choose it.
  const shownFiles = embedded ? manifest.filter((file) => reviewFileKey(file) === (scopedActiveFile || (firstFile ? reviewFileKey(firstFile) : ''))) : manifest;
  return <section ref={keepFocus} tabIndex={-1} className={`reviewPane${embedded ? ' reviewPane--embedded' : ''}${recovering ? ' reviewPane--recovering' : ''}`} aria-label="Changeset review" aria-busy={loading} data-proposal-id={proposal.proposal_id}>
    <ReviewLeftLine notice={model.leftNotice} />
    <header className="reviewPane__header">
      {!aggregate && <span className="reviewPane__avatar gormlin-avatar-pair" aria-hidden="true">{avatarInitials(author)}</span>}
      <div className="reviewPane__intent"><h2 title={proposal.intent}>{proposal.intent}</h2>{!embedded && !aggregate && <p title={taskTitle || undefined}>{author ? `${author} proposed this change` : 'Proposed'} · <time dateTime={proposal.created_at}>{new Date(proposal.created_at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}</time></p>}</div>
      <span className="reviewPane__count">{manifest.length === 1 ? '1 file' : `${manifest.length} files`}</span><span className="reviewPane__added">+{added}</span><span className="reviewPane__removed">−{removed}</span>
      {/* Only the controls this state can use are offered; a busy or briefly unavailable one stays focusable. */}
      <div className="reviewPane__actions">
        {canRevertReview(proposal) && <ReviewRevertButton key={`${proposal.proposal_id}:${proposal.revision}`} proposal={proposal} runId={proposal.run_id} journal={model.journal} onRefresh={model.refresh} />}
        {canApproveReview(proposal) && <button type="button" className="reviewPane__approve" aria-busy={model.approving || undefined} aria-disabled={!model.canApprove || undefined} onClick={() => void model.approve()}>{model.approving ? 'Approving…' : proposal.state === 'partially_landed' ? 'Retry remaining repositories' : 'Approve change'}</button>}
        {proposal.state === 'proposed' && <ReviewFeedbackButton key={proposal.proposal_id} proposal={proposal} runId={proposal.run_id} journal={model.journal} stale={model.stale} onRefresh={model.refresh} />}
        {proposal.state === 'proposed' && <ReviewRejectButton key={`reject:${proposal.proposal_id}`} proposal={proposal} runId={proposal.run_id} journal={model.journal} stale={model.stale} onRefresh={model.refresh} />}
        {firstFile && <button type="button" aria-busy={model.openingEditor || undefined} aria-disabled={!model.canOpenEditor || undefined} onClick={() => { const file = manifest.find((item) => reviewFileKey(item) === scopedActiveFile) ?? firstFile; if (file) void model.openEditor(file.path, file.location_id); }}><svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M9.4 2.6h4v4M13.4 2.6L7.6 8.4M12.4 9.4v3.2a1 1 0 01-1 1H3.4a1 1 0 01-1-1V4.6a1 1 0 011-1h3.2" /></svg>{model.openingEditor ? 'Launching…' : 'Open in editor'}</button>}
      </div>
    </header>
    {manifest.length > 0 && <nav className="reviewPane__index" aria-label="Files in this change"><div className="reviewPane__indexScroll">{manifest.map((file, index) => <button type="button" key={reviewFileKey(file)} aria-current={(scopedActiveFile || (firstFile && reviewFileKey(firstFile))) === reviewFileKey(file) ? 'location' : undefined} onClick={() => jump(reviewFileKey(file))} title={aggregate ? `${file.repository}\n${file.path}` : file.path} aria-label={aggregate ? `${file.repository} · ${file.path}` : undefined}>
      <span>{file.path.split('/').pop()}</span><span className="reviewPane__added">+{file.added}</span><span className="reviewPane__removed">−{file.removed}</span><span className="sr-only">File {index + 1} of {manifest.length}, {file.disposition}</span>
    </button>)}</div></nav>}
    {proposal.state === 'changes_requested' && <ReviewFeedbackOutcome feedback={feedback} replacement={replacement} onSelect={model.select} />}
    {/* An editor that opened shows itself; only a launch that failed is said here. */}
    {model.actions[0]?.action === 'open_editor' && (model.actions[0].state === 'failed' || model.actions[0].state === 'interrupted') && <div className="reviewPane__outcome" role="alert"><StatusIndicator state={stateFor('failed')} /><span>{model.actions[0].error ? <CodedMessage text={model.actions[0].error} /> : 'The editor did not open.'}</span></div>}
    {proposal.state === 'proposed' && model.actions[0]?.action === 'approve' && model.actions[0].state === 'cancelled' && <div className="reviewPane__outcome" role="status"><StatusIndicator state={stateFor('cancelled')} /><span>Landing cancelled before the change was applied</span></div>}
    {proposal.state !== 'proposed' && proposal.state !== 'changes_requested' && <div className="reviewPane__outcome" role="status"><span aria-hidden={partial || undefined}><StatusIndicator showWord={!partial} state={stateFor(['landed', 'reverted', 'rejected'].includes(proposal.state) ? 'completed' : proposal.state === 'failed' ? 'failed' : ['interrupted', 'revert_interrupted'].includes(proposal.state) ? 'failed' : partial ? 'holding' : 'running')} /></span>
      <span>{proposal.state === 'partially_landed' ? 'Change partially landed' : proposal.state === 'partially_reverted' ? 'Change partially reverted' : proposal.state === 'landed' ? 'Change landed' : proposal.state === 'rejected' ? 'Change rejected' : proposal.state === 'approved' ? 'Approved · waiting for landing' : proposal.state === 'landing' ? 'Landing approved change' : proposal.state === 'interrupted' ? 'Landing interrupted' : proposal.state === 'revert_queued' ? 'Revert queued' : proposal.state === 'reverting' ? aggregate ? 'Creating inverse commits' : 'Creating the inverse commit' : proposal.state === 'reverted' ? aggregate ? 'Change reverted by inverse commits' : 'Change reverted by an inverse commit' : proposal.state === 'revert_interrupted' ? 'Revert interrupted' : proposal.state}</span>
      {model.actions[0]?.error && <span><CodedMessage text={model.actions[0].error} /></span>}
      {!aggregate && (proposal.state === 'approved' || proposal.state === 'landing') && <ReviewCancelLandingButton key={`cancel:${proposal.proposal_id}`} proposal={proposal} runId={proposal.run_id} journal={model.journal} onRefresh={model.refresh} />}
    </div>}
    {rejectionReason !== undefined && <details className="reviewPane__feedbackDetails reviewPane__helper"><summary>Rejection reason</summary>
      <dl><dt>Submitted reason</dt><dd className="reviewRetained__text">{rejectionReason}</dd></dl>
    </details>}
    {model.actionError && <p role="alert" className="reviewPane__error"><CodedMessage text={model.actionError} /></p>}
    {recovering && <ReviewRecoveryPanel key={`${proposal.proposal_id}:${proposal.revision}`} client={model.client} proposal={proposal} runId={proposal.run_id} journal={model.journal} onRefresh={model.refresh} />}
    <div className="reviewPane__scroll" ref={scroll} tabIndex={0} aria-label={embedded ? 'Diff of the selected file' : 'Continuous diff of all changed files'}>
      {shownFiles.map((file) => <ReviewDiffFile key={`${proposal.digest}:${reviewFileKey(file)}`} file={file} diff={diffs.get(reviewFileKey(file))} compact={embedded} index={manifest.indexOf(file)} total={manifest.length}
        loadRows={(offset, limit) => readReviewDiffRows(model.client, proposal, file, offset, limit)} onReload={model.refresh}
        elementRef={(element) => { if (element) files.current.set(reviewFileKey(file), element); else files.current.delete(reviewFileKey(file)); }} />)}
    </div>
  </section>;
}
