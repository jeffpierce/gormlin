import { CodedMessage } from '../shell/CodedMessage';
import type { HostClient } from '../bridge/client';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import { isRunSetReview } from '../bridge/reviewProposal';
import type { DAGLogEntry, DAGRunSnapshot } from '../bridge/generated/dag.gen';
import { reviewFileKey, reviewManifest } from '../review/reviewManifest';
import { DAGJobsArtifactsEvidence } from './DAGJobsArtifactsEvidence';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';
import { DAGLogExport } from './DAGLogExport';
import { dateText } from './DAGJobsShared';
import { reasonText } from './reasonText';

type ReviewList = { readonly proposals?: readonly ReviewProposal[]; readonly loading: boolean; readonly olderLoading: boolean; readonly hasMore: boolean; readonly error: string; readonly loadOlder: () => void };

/** A log reason is either a machine code (shown in words) or a sentence the host wrote (shown as is). */
const logReason = (reason: string): string => /^[a-z0-9_]+$/.test(reason) ? reasonText(reason) : reason;

function TransitionRow({ entry, run }: { readonly entry: DAGLogEntry; readonly run: DAGRunSnapshot }) {
  const task = entry.task_id ? run.tasks.find((item) => item.task_id === entry.task_id) : undefined;
  const subject = task ? task.spec.title || task.spec.key : entry.task_id ? 'A task' : 'The run';
  return <p className="dagJobs__ids"><time dateTime={entry.created_at}>{dateText(entry.created_at)}</time> · {reasonText(entry.event)} · {subject}{entry.reason ? ` · ${logReason(entry.reason)}` : ''}</p>;
}

/** The run's failed artifact commands and its transitions, inside Board's Run history disclosure. */
export function DAGJobsRunEvidence({ run, artifacts }: { readonly run: DAGRunSnapshot; readonly artifacts: DAGJobsArtifactsController }) {
  return <>
    <DAGJobsArtifactsEvidence artifacts={artifacts} />
    <details className="dagJobs__logs"><summary>Transitions ({run.logs.length})</summary>{run.logs.length === 0 ? <p>No transitions observed.</p> : run.logs.slice(0, 100).map((entry) => <TransitionRow key={`${entry.sequence}:${entry.event}`} entry={entry} run={run} />)}{run.logs_pruned_through > 0 && <p>Older transitions are no longer retained.</p>}</details>
  </>;
}

/** The run's review proposals and its transition-log export, shown on the Board under their own headings. */
export function DAGJobsRunWork({ client, run, review, onReviewProposal }: { readonly client: HostClient; readonly run: DAGRunSnapshot; readonly review: ReviewList; readonly onReviewProposal?: (id: string, target?: ReviewOpenTarget) => void }) {
  return <>
    <ReviewProposals {...review} onReviewProposal={onReviewProposal} />
    <DAGLogExport key={run.run_id} client={client} run={run} />
  </>;
}

function ProposalOwner({ proposal }: { readonly proposal: ReviewProposal }) {
  if (isRunSetReview(proposal)) return <>Whole run</>;
  return <>{[proposal.task_title, proposal.agent_display_name].filter(Boolean).join(' · ') || 'Task change'}</>;
}

function ReviewProposals({ proposals, loading, error, hasMore, olderLoading, loadOlder, onReviewProposal }: ReviewList & { readonly onReviewProposal?: (id: string, target?: ReviewOpenTarget) => void }) {
  return <section className="dagJobs__reviews" aria-label="Review proposals"><div className="dagJobs__artifactsHeader"><h3>REVIEW PROPOSALS</h3><span>{loading ? 'reading…' : proposals ? `${proposals.length} shown${hasMore ? ' · more saved' : ''}` : 'not read yet'}</span></div>
    {error && <p className="dagJobs__error" role="alert"><CodedMessage text={error} /></p>}
    {!loading && !error && (!proposals || proposals.length === 0) && <p className="dagJobs__empty">No review proposal is associated with this run.</p>}
    {proposals?.map((proposal) => <article className="dagJobs__proposal" key={proposal.proposal_id}><header><div><strong>{proposal.intent || 'Proposed change'}</strong><span>{reasonText(proposal.state)} · <ProposalOwner proposal={proposal} /></span></div>{onReviewProposal && <button type="button" onClick={() => onReviewProposal(proposal.proposal_id)}>Review this change</button>}</header>
      <p className="dagJobs__ids">{isRunSetReview(proposal) ? proposal.repository_captures.map((capture) => capture.repository).join(' · ') : proposal.repository || 'Repository not reported'}</p>
      <ul>{reviewManifest(proposal).map((file) => <li key={`${proposal.proposal_id}:${reviewFileKey(file)}`}><span className="dagJobs__mono">{file.path}</span><span>{file.disposition}{file.binary ? ' · binary' : ` · +${file.added} / −${file.removed}`}</span></li>)}</ul></article>)}
    {hasMore ? <div className="dagJobs__page"><button type="button" disabled={olderLoading} onClick={loadOlder}>{olderLoading ? 'Loading older…' : error ? 'Retry older proposals' : 'Load older proposals'}</button></div> : null}</section>;
}
