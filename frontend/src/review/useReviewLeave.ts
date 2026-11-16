import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import { createUIEventReporter } from '../diagnostic/uiEvent';
import { useAnnouncer } from '../shell/useAnnouncer';
import { nextReviewSelection, reviewLeftText, type ReviewSelectionOrigin } from './reviewSelection';

/** As long as the shell's other one-line confirmations stay. */
const NOTICE_MS = 10_000;

export interface ReviewLeftNotice { readonly text: string; readonly title: string; readonly proposalId: string }

export interface ReviewLeaveInput {
  readonly client: HostClient;
  readonly runId: string;
  readonly selected: string;
  readonly origin: ReviewSelectionOrigin;
  /** One value per selection: a refresh keeps it, opening the same change again changes it. */
  readonly identity: string;
  /** The shown change as last read, or null while it has not been read. */
  readonly proposal: ReviewProposal | null;
  readonly proposals: readonly ReviewProposal[];
  readonly moveTo: (proposalId: string) => void;
}

/**
 * A shown change that finishes leaves the pane at once, for the next change of
 * the run that needs the person or for the empty pane. The person hears it once
 * (polite), reads one line in the pane for a few seconds, and the host log gets
 * a receipt naming the change, its final state, what the pane moved to and why.
 */
export function useReviewLeave({ client, runId, selected, origin, identity, proposal, proposals, moveTo }: ReviewLeaveInput) {
  const reporter = useRef<ReturnType<typeof createUIEventReporter>>();
  useEffect(() => {
    reporter.current = createUIEventReporter((event) => client.uiEvent(event));
    return () => { reporter.current?.dispose(); reporter.current = undefined; };
  }, [client]);
  const { announce } = useAnnouncer();
  const [notice, setNotice] = useState<ReviewLeftNotice | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const clearNotice = useCallback(() => { clearTimeout(timer.current); setNotice(null); }, []);
  useEffect(() => () => clearTimeout(timer.current), []);
  useEffect(() => { clearNotice(); }, [runId, clearNotice]);
  const shown = useRef({ identity: '', sawUnfinished: false });
  const latest = useRef({ proposals, moveTo, runId }); latest.current = { proposals, moveTo, runId };
  const state = proposal !== null && proposal.proposal_id === selected ? proposal.state : undefined;
  const needsPerson = proposal !== null && proposal.proposal_id === selected ? proposal.needs_person : undefined;
  const title = proposal?.intent ?? '';

  useEffect(() => {
    if (shown.current.identity !== identity) shown.current = { identity, sawUnfinished: false };
    if (selected === '' || state === undefined) return;
    const decision = nextReviewSelection({ items: latest.current.proposals, selected, origin, observed: state, observedNeedsPerson: needsPerson, sawUnfinished: shown.current.sawUnfinished });
    if (decision.kind === 'stay') { shown.current.sawUnfinished = decision.sawUnfinished; return; }
    if (decision.kind !== 'leave') return;
    reporter.current?.report({ level: 'info', event: 'review.pane_left_finished', surface: 'board',
      fields: { run_id: latest.current.runId, proposal_id: selected, final_state: state, moved_to: decision.next || 'none', cause: decision.cause } });
    // A change already finished when opened, or one that no longer needs the person, leaves without a notice.
    if (decision.cause !== 'finished_on_load' && decision.cause !== 'not_needed') {
      const text = reviewLeftText(state);
      clearTimeout(timer.current);
      setNotice({ text, title, proposalId: selected });
      timer.current = setTimeout(() => setNotice(null), NOTICE_MS);
      announce('polite', title ? `${text}: ${title}` : `${text}.`);
    }
    latest.current.moveTo(decision.next);
  }, [announce, identity, needsPerson, origin, selected, state, title]);

  return { notice, clearNotice };
}
