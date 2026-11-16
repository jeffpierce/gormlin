// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { BoardReviewLayout, ReviewLayoutControl, type ReviewLayout } from '../../../src/review/BoardReviewLayout';
import { ReviewPane } from '../../../src/review/ReviewPane';
import { reviewFixtureModel } from '../reviewFixtureModel';
import './review-fixture.css';

type Surface = 'board' | 'chat';

/** The review pane over a fixed three-file changeset, as the Board pane or as the inline card in a conversation. */
function ReviewFixture() {
  const [surface, setSurface] = useState<Surface>(() => new URLSearchParams(window.location.search).get('view') === 'chat' ? 'chat' : 'board');
  const [layout, setLayout] = useState<ReviewLayout>('stacked');
  const [width, setWidth] = useState(window.innerWidth);
  const [last, setLast] = useState('');
  const model = useMemo(() => reviewFixtureModel((action) => setLast(action)), []);
  useEffect(() => {
    const resize = () => setWidth(window.innerWidth);
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, []);
  const choose = (next: Surface) => { setSurface(next); window.history.replaceState(null, '', next === 'chat' ? '?view=chat' : '?view=board'); };
  return <div className="reviewFixture">
    <header className="reviewFixture__bar">
      <strong>Review diff fixture</strong>
      <div role="group" aria-label="Where the review is shown" className="reviewFixture__choice">
        <button type="button" aria-pressed={surface === 'board'} onClick={() => choose('board')}>Board pane</button>
        <button type="button" aria-pressed={surface === 'chat'} onClick={() => choose('chat')}>Chat card</button>
      </div>
      {surface === 'board' && <ReviewLayoutControl layout={layout} onChange={setLayout} />}
      <span>{width}px wide · {width >= 1600 ? 'two line-number gutters' : 'one line-number gutter'}</span>
      <span role="status">{last && `Last action: ${last} (no host here)`}</span>
    </header>
    <main className="reviewFixture__stage">
      {surface === 'board'
        ? <BoardReviewLayout layout={layout} board={<div className="reviewFixture__board">Board</div>} review={<ReviewPane model={model} />} />
        : <div className="reviewFixture__chat"><p>wave 1 is airborne, 8 tasks. go-luna's diff is below; the board has the rest.</p><ReviewPane model={model} embedded /></div>}
    </main>
  </div>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<StrictMode><ReviewFixture /></StrictMode>);
