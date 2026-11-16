// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ChatTabStrip } from '../../../src/shell/ChatTabStrip';
import { Transcript } from '../../../src/shell/Transcript';
import { TranscriptViewport } from '../../../src/shell/TranscriptViewport';
import { Composer } from '../../../src/shell/Composer';
import { BoardReviewLayout, ReviewLayoutControl, type ReviewLayout } from '../../../src/review/BoardReviewLayout';
import { ReviewPane } from '../../../src/review/ReviewPane';
import { BoardPanesProvider } from '../../../src/shell/BoardPaneDragLayer';
import { BoardPaneConversation } from '../../../src/shell/BoardPaneConversation';
import { useBoardPaneState, type BoardPaneReport } from '../../../src/shell/useBoardPaneState';
import { useBoardPaneDrag } from '../../../src/shell/useBoardPaneDrag';
import type { BoardPaneContextValue } from '../../../src/shell/boardPaneContext';
import type { InboxComposerControl } from '../../../src/shell/PendingInbox';
import type { RouteModelChoice } from '../../../src/shell/routeModelChoice';
import { readShellLayout, saveShellLayout } from '../../../src/shell/shellLayoutPreferences';
import { transcriptRevision } from '../../../src/shell/layoutTranscriptPresentation';
import { reviewFixtureModel } from '../reviewFixtureModel';
import { useFakeConversations } from './fakeConversations';
import './drag-fixture.css';

const IDLE_INBOX: InboxComposerControl = { chips: [], busy: false, interrupt: async () => undefined, escape: () => false,
  edit: async () => undefined, remove: async () => undefined, retry: async () => undefined, restore: async () => undefined,
  pauseEdit: () => undefined, cancelEdit: () => undefined };
const FIXTURE_ROUTE = { vendor_model_id: 'fixture-model' } as unknown as RouteModelChoice;
const noToolCalls = () => null;
type Stage = 'board' | 'browser';

/**
 * The wide shell's chat tab strip beside a Board with two panes, with fake
 * conversations and no host. Drag a tab onto a pane, use a tab's menu
 * (right-click, Shift+F10 or the context-menu key), close a tab, switch to
 * Browser and drag there, or reload: placements are kept in the same saved
 * layout the app uses. The log lists every decision the app would report.
 */
function DragFixture() {
  const fake = useFakeConversations();
  const allIds = useMemo(() => Object.keys(fake.conversations), [fake.conversations]);
  const [open, setOpen] = useState<readonly string[]>(allIds);
  const [active, setActive] = useState(allIds[0]);
  const [stage, setStage] = useState<Stage>('board');
  const [narrow, setNarrow] = useState(false);
  const [layout, setLayoutState] = useState<ReviewLayout>(() => readShellLayout().reviewLayout);
  const [log, setLog] = useState<readonly string[]>([]);
  const [said, setSaid] = useState('');
  const review = useMemo(() => reviewFixtureModel(), []);
  const titleOf = (id: string) => fake.conversations[id]?.title ?? 'Conversation';
  const report = (item: BoardPaneReport) => setLog((lines) => [[item.level, item.event, item.conversationId ?? '-', item.cause ?? '-', JSON.stringify(item.fields)].join('  '), ...lines].slice(0, 10));
  const state = useBoardPaneState({ enabled: !narrow, openIds: open, titleOf, report, announce: setSaid, reveal: () => setStage('board') });
  const drag = useBoardPaneDrag({ enabled: !narrow, elements: state.elements, place: state.place, titleOf, report });
  const setLayout = (next: ReviewLayout) => { setLayoutState(next); saveShellLayout({ ...readShellLayout(), reviewLayout: next }); };
  const renderConversation = (id: string, giveBack: () => void) => {
    const conversation = fake.conversations[id];
    return <BoardPaneConversation key={id} inbox={IDLE_INBOX} noHost={false} renderToolCall={noToolCalls} onGiveBack={giveBack}
      onSend={(text) => fake.send(id, text)} onStop={() => undefined} onDraft={(text) => fake.setDraft(id, text)}
      view={{ id, title: titleOf(id), note: conversation === undefined ? 'This conversation could not be opened.' : null, messages: conversation?.messages ?? [],
        draft: conversation?.draft ?? '', images: [], modelLabel: 'fixture-model', selectedRouteModel: FIXTURE_ROUTE, agentId: 'agent:prime:main', waitingReply: null }} />;
  };
  const context: BoardPaneContextValue = { enabled: !narrow, placements: state.placements, panes: state.panes, register: state.register,
    place: state.place, giveBack: state.giveBack, beginTabDrag: drag.begin, renderConversation };
  const shownActive = open.includes(active) ? active : open[0];
  const current = shownActive === undefined ? undefined : fake.conversations[shownActive];
  const unavailable = (what: string) => () => setSaid(`${what} is not part of this fixture.`);

  return <BoardPanesProvider value={context} store={drag.store}>
    <div className="dragFixture">
      <header className="dragFixture__bar">
        <strong>Chat tab to Board pane</strong>
        <label><input type="checkbox" checked={narrow} onChange={(event) => setNarrow(event.target.checked)} /> Narrow shell</label>
        <button type="button" onClick={() => setOpen(allIds)} disabled={open.length === allIds.length}>Reopen closed tabs</button>
        <span role="status" className="dragFixture__said">{said}</span>
      </header>
      <ol className="dragFixture__log" aria-label="Decisions the app would log">{log.map((line, index) => <li key={`${index}:${line}`}>{line}</li>)}</ol>
      <main className="dragFixture__body">
        <section className="dragFixture__chat" aria-label="Chat">
          <ChatTabStrip tabs={open.map((id) => ({ id, title: titleOf(id), ariaLabel: titleOf(id) }))} activeTabId={shownActive} onActivate={setActive}
            onClose={(id) => setOpen((ids) => ids.filter((item) => item !== id))} onDuplicate={unavailable('Branch')} onMute={unavailable('Mute')} onNew={unavailable('New conversation')} />
          {current !== undefined && <>
            <div className="dragFixture__transcript"><TranscriptViewport key={current.id} revision={transcriptRevision(current.messages)}>
              <Transcript messages={current.messages} renderToolCall={noToolCalls} parentConversationId={current.id} />
            </TranscriptViewport></div>
            <Composer onSend={(text) => fake.send(current.id, text)} modelLabel="fixture-model" effortLevel={null} effortOverride="" effortSource="admin"
              accessTier={null} noHost={false} selectedRouteModel={FIXTURE_ROUTE} value={current.draft} onValueChange={(text) => fake.setDraft(current.id, text)} inbox={IDLE_INBOX} />
          </>}
        </section>
        <section className="dragFixture__stage" aria-label="Stage">
          <div className="dragFixture__stageBar">
            <div role="group" aria-label="Stage tab" className="dragFixture__choice">
              {(['board', 'browser'] as const).map((tab) => <button key={tab} type="button" aria-pressed={stage === tab} onClick={() => setStage(tab)}>{tab === 'board' ? 'Board' : 'Browser'}</button>)}
            </div>
            {stage === 'board' && <ReviewLayoutControl layout={layout} onChange={setLayout} />}
          </div>
          <div className="dragFixture__stageBody" hidden={stage !== 'board'}>
            <BoardReviewLayout layout={layout} review={<ReviewPane model={review} />} board={<div className="dragFixture__board" data-board-run-view="" tabIndex={-1} aria-label="Board run view">
              <h3>Board</h3><p>The run view: holds, agents and recent work show here.</p><button type="button">A Board control</button></div>} />
          </div>
          {stage === 'browser' && <div className="dragFixture__browser">A web page. In the app this is a native window above the page; a tab dropped here does nothing.</div>}
        </section>
      </main>
    </div>
  </BoardPanesProvider>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<StrictMode><DragFixture /></StrictMode>);
