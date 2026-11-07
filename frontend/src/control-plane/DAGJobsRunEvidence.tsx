import { CodedMessage } from '../shell/CodedMessage';
import type { HostClient } from '../bridge/client';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import { isRunSetReview } from '../bridge/reviewProposal';
import type { DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { reviewFileKey, reviewManifest } from '../review/reviewManifest';
import { DAGJobsArtifactsEvidence } from './DAGJobsArtifactsEvidence';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';
import { DAGLogExport } from './DAGLogExport';

export interface DAGJobsRunEvidenceProps {
  readonly client: HostClient; readonly run: DAGRunSnapshot; readonly task?: DAGTaskSnapshot;
  readonly artifacts: DAGJobsArtifactsController;
  readonly review: { readonly proposals?: readonly ReviewProposal[]; readonly loading: boolean; readonly olderLoading: boolean; readonly hasMore: boolean; readonly error: string; readonly loadOlder: () => void };
  readonly onReviewProposal?: (id: string, target?: ReviewOpenTarget) => void;
}

/** Record bodies live inside Board's existing Run identity disclosure. */
export function DAGJobsRunEvidence({ client, run, task, artifacts, review, onReviewProposal }: DAGJobsRunEvidenceProps) {
  return <>
    <p className="dagJobs__ids">run {run.run_id} · revision {run.revision} · parent {run.parent.conversation_id || 'not observed'} · definition {run.definition_digest || 'not observed'} · binding {run.parent_binding.model_binding_id || 'not observed'} · created {run.created_at}</p>
    {task && <p className="dagJobs__ids">Task {task.task_id} · current attempt {task.current_attempt_id || 'not observed'}</p>}
    <DAGJobsArtifactsEvidence artifacts={artifacts} />
    <details className="dagJobs__logs"><summary>Transition evidence ({run.logs.length})</summary>{run.logs.length === 0 ? <p>No transition entries observed.</p> : run.logs.slice(0, 100).map((entry) => <p className="dagJobs__ids" key={`${entry.sequence}:${entry.event}`}>#{entry.sequence} · {entry.event} · {entry.task_id || 'run'} · {entry.attempt_id || 'attempt not observed'}{entry.reason ? ` · ${entry.reason}` : ''}</p>)}{run.logs_pruned_through > 0 && <p>Earlier transitions are pruned through sequence {run.logs_pruned_through}.</p>}</details>
    <ReviewProposals {...review} onReviewProposal={onReviewProposal} />
    <DAGLogExport key={run.run_id} client={client} run={run} />
  </>;
}

function ReviewProposals({ proposals, loading, error, hasMore, olderLoading, loadOlder, onReviewProposal }: DAGJobsRunEvidenceProps['review'] & { readonly onReviewProposal?: DAGJobsRunEvidenceProps['onReviewProposal'] }) {
  return <section className="dagJobs__reviews" aria-label="Retained review proposals"><div className="dagJobs__artifactsHeader"><h3>REVIEW PROPOSALS</h3><span>{loading ? 'reading retained records…' : proposals ? `${proposals.length} proposals shown${hasMore ? ' · more retained' : ''}` : 'not read yet'}</span></div>{error && <p className="dagJobs__error" role="alert"><CodedMessage text={error} /></p>}{!loading && !error && (!proposals || proposals.length === 0) && <p className="dagJobs__empty">No retained review proposal is associated with this run.</p>}{proposals?.map((proposal) => <article className="dagJobs__proposal" key={proposal.proposal_id}><header><div><strong>{proposal.intent || proposal.proposal_id}</strong><span>{proposal.state} · revision {proposal.revision}{!isRunSetReview(proposal) && ` · ${proposal.standing_agent_id}`}</span></div>{onReviewProposal && <button type="button" onClick={() => onReviewProposal(proposal.proposal_id)}>Review this change</button>}</header><p className="dagJobs__ids">{isRunSetReview(proposal) ? proposal.repository_captures.map((capture) => `${capture.repository} · base ${capture.base_commit}`).join(' · ') : `${proposal.repository} · base ${proposal.base_commit || 'not observed'}`} · digest {proposal.digest || 'not observed'}</p><ul>{reviewManifest(proposal).map((file) => <li key={`${proposal.proposal_id}:${reviewFileKey(file)}`}><span className="dagJobs__mono">{file.path}</span><span>{file.disposition}{file.binary ? ' · binary' : ` · +${file.added} / −${file.removed}`}</span></li>)}</ul></article>)}{hasMore ? <div className="dagJobs__page"><button type="button" disabled={olderLoading} onClick={loadOlder}>{olderLoading ? 'Loading older…' : error ? 'Retry older proposals' : 'Load older proposals'}</button></div> : null}</section>;
}
