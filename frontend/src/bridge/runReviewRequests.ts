import type { ClientRequest } from './clientRequests';
import { parseReviewProposal } from './reviewProposalParser';
import { isRunSetReview } from './reviewWire';
import { RUN_REVIEW_CAPTURE, type RunReviewClient } from './runReviewWire';

export function runReviewRequests(request: ClientRequest): RunReviewClient {
  return { async captureRunReview(command) {
    const value = await request('command', RUN_REVIEW_CAPTURE, { ...command }, [RUN_REVIEW_CAPTURE], 30_000);
    if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('The host returned an invalid run review capture.');
    const row = value as Record<string, unknown>, proposal = parseReviewProposal(row.proposal);
    if (row.command_id !== command.command_id || typeof row.replayed !== 'boolean' || !isRunSetReview(proposal)) throw new Error('The run review capture did not match its command.');
    const actual = proposal.origin.run_review_set.source_set;
    if (Object.entries(command.source_set).some(([key, value]) => actual[key as keyof typeof actual] !== value)) throw new Error('The run review capture did not match the complete source set.');
    return { command_id: command.command_id, proposal, replayed: row.replayed };
  } };
}
