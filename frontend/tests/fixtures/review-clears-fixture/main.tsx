// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import '../../../src/control-plane/DAGJobs.css';
import { StrictMode, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import type { DAGRunSnapshot } from '../../../src/bridge/generated/dag.gen';
import { Announcer, ANNOUNCER_POLITE_ID } from '../../../src/shell/Announcer';
import { useBusyActivationGuard } from '../../../src/primitives/keyboard/busyActivation';
import { BoardReviewLayout, ReviewLayoutControl, type ReviewLayout } from '../../../src/review/BoardReviewLayout';
import { ReviewPane } from '../../../src/review/ReviewPane';
import { useReview } from '../../../src/review/useReview';
import { withObservedReviewStates } from '../../../src/review/reviewSelection';
import { useDAGJobsReviews } from '../../../src/control-plane/useDAGJobsReviews';
import { DAGJobsRunWork } from '../../../src/control-plane/DAGJobsRunEvidence';
import { createFakeReviewHost, FIXTURE_RUN, type FakeReviewHost } from './fakeReviewHost';
import './review-clears-fixture.css';

/** The run the Board shows; only its identity and revision are read here. */
const FIXTURE_RUN_SNAPSHOT = { run_id: FIXTURE_RUN, revision: 7, title: 'Fixture run' } as unknown as DAGRunSnapshot;
const JOURNAL_PREFIX = 'gormlin.review.command-retention.v1:';

/** The Board's run list and the review pane, wired as the shell wires them, over the fake host. */
function BoardWithReview({ fake, layout }: { readonly fake: FakeReviewHost; readonly layout: ReviewLayout }) {
  const model = useReview(fake.client, true, FIXTURE_RUN);
  const jobReviews = useDAGJobsReviews(fake.client, FIXTURE_RUN, FIXTURE_RUN_SNAPSHOT.revision);
  const board = <div className="reviewClears__board">
    <p className="reviewClears__hint">Board · selected run (this list is read once; the review pane&apos;s newer read gives each change its state)</p>
    <DAGJobsRunWork client={fake.client} run={FIXTURE_RUN_SNAPSHOT} review={{ ...jobReviews, proposals: withObservedReviewStates(jobReviews.proposals, model.proposals) }} onReviewProposal={(id) => model.select(id)} />
  </div>;
  return <BoardReviewLayout layout={layout} board={board} review={<ReviewPane model={model} onSelectRetained={(run, id) => model.selectIn(run, id)} />} />;
}

/**
 * Approve the change shown in the review pane: the fake host lands it in about
 * two seconds and the pane moves to the run's next change with a "Change
 * landed" line. Approving the last one leaves "No change to review." The
 * Board's list (or Saved review requests) opens a landed change again, with
 * Revert. The log lists what the host did and what the app would report.
 */
function ReviewClearsFixture() {
  const [lines, setLines] = useState<readonly string[]>([]);
  const log = useCallback((line: string) => setLines((old) => [`${new Date().toLocaleTimeString()}  ${line}`, ...old].slice(0, 60)), []);
  const failNext = useRef(false);
  const [failChecked, setFailChecked] = useState(false);
  const fake = useMemo(() => createFakeReviewHost(log, () => { const fails = failNext.current; failNext.current = false; setFailChecked(false); return fails; }), [log]);
  const [mount, setMount] = useState(0);
  const [layout, setLayout] = useState<ReviewLayout>('side');
  const [hostStates, setHostStates] = useState(fake.states());
  useBusyActivationGuard();
  useEffect(() => { const timer = setInterval(() => setHostStates(fake.states()), 400); return () => clearInterval(timer); }, [fake]);
  // What a screen reader hears: every text written into the shell's polite live region.
  useEffect(() => {
    let last = '';
    const observer = new MutationObserver(() => { const text = document.getElementById(ANNOUNCER_POLITE_ID)?.textContent ?? ''; if (text && text !== last) log(`said  "${text}"`); last = text; });
    observer.observe(document.body, { subtree: true, childList: true, characterData: true });
    return () => observer.disconnect();
  }, [log]);
  const reset = () => {
    try { for (const key of Object.keys(window.localStorage)) if (key.startsWith(JOURNAL_PREFIX)) window.localStorage.removeItem(key); } catch { /* storage may be unavailable */ }
    fake.reset(); setMount((value) => value + 1);
  };
  return <>
    <Announcer />
    <div className="reviewClears">
      <header className="reviewClears__bar">
        <strong>Review clears after approval</strong>
        <button type="button" onClick={() => { log('page  restart: the review pane starts again with nothing selected'); setMount((value) => value + 1); }}>Restart the app</button>
        <button type="button" onClick={reset}>Reset the run</button>
        <button type="button" onClick={fake.addProposal}>Add a proposed change</button>
        <label><input type="checkbox" checked={failChecked} onChange={(event) => { failNext.current = event.target.checked; setFailChecked(event.target.checked); }} /> Next landing fails</label>
        <ReviewLayoutControl layout={layout} onChange={setLayout} />
      </header>
      <p className="reviewClears__states" aria-label="Host state">Host: {hostStates}</p>
      <ol className="reviewClears__log" aria-label="What the host did and what the app would report">{lines.map((line, index) => <li key={`${lines.length - index}`}>{line}</li>)}</ol>
      <main className="reviewClears__stage"><BoardWithReview key={mount} fake={fake} layout={layout} /></main>
    </div>
  </>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<StrictMode><ReviewClearsFixture /></StrictMode>);
