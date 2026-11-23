// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useCallback, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Transcript } from '../../../src/shell/Transcript';
import { TranscriptViewport } from '../../../src/shell/TranscriptViewport';
import { Composer } from '../../../src/shell/Composer';
import { BoardPaneConversation } from '../../../src/shell/BoardPaneConversation';
import { Announcer } from '../../../src/shell/Announcer';
import { useAnnouncer } from '../../../src/shell/useAnnouncer';
import { useKeyboardMap } from '../../../src/shell/useKeyboardMap';
import { useBusyActivationGuard } from '../../../src/primitives/keyboard/busyActivation';
import { useLayoutToolCalls } from '../../../src/shell/useLayoutToolCalls';
import { useBackgroundCalls } from '../../../src/shell/useBackgroundCalls';
import { BackgroundCallsContext } from '../../../src/shell/backgroundCallsContext';
import { RunInBackgroundButton, RunInBackgroundNote } from '../../../src/shell/RunInBackground';
import { transcriptRevision } from '../../../src/shell/layoutTranscriptPresentation';
import type { InboxComposerControl } from '../../../src/shell/PendingInbox';
import type { RouteModelChoice } from '../../../src/shell/routeModelChoice';
import { useFakeHost, type PressOutcome } from './fakeHost';
import './background-fixture.css';

const inboxFor = (busy: boolean): InboxComposerControl => ({ chips: [], busy, interrupt: async () => undefined, escape: () => false,
  edit: async () => undefined, remove: async () => undefined, retry: async () => undefined, restore: async () => undefined,
  pauseEdit: () => undefined, cancelEdit: () => undefined });
const FIXTURE_ROUTE = { vendor_model_id: 'fixture-model' } as unknown as RouteModelChoice;
const OUTCOMES: Readonly<Record<PressOutcome, string>> = { moved: 'Moves it', already_finished: 'It had just finished', time_limit_first: 'Its time limit came first', already_stopping: 'It was already being stopped', unconfirmed: 'The reply is lost' };

/**
 * Chat and a Board pane, each with a turn waiting on a command, over a fake
 * host. Press Run in background beside Stop or on the command's row, or Ctrl+B
 * (Cmd+B on a Mac) with the keyboard in either conversation. The log lists
 * every decision the app and host would report.
 */
function BackgroundFixture() {
  const [lines, setLines] = useState<readonly string[]>([]);
  const log = useCallback((line: string) => setLines((old) => [`${new Date().toLocaleTimeString()}  ${line}`, ...old].slice(0, 40)), []);
  const fake = useFakeHost(log);
  const [narrow, setNarrow] = useState(false);
  const [said, setSaid] = useState('');
  const { announce } = useAnnouncer();
  useBusyActivationGuard();
  const background = useBackgroundCalls({ client: fake.client, conversations: fake.conversations, activeId: 'conv-chat',
    announce: (level, text) => { announce(level, text); setSaid(text); }, openJobs: () => log('ui    Jobs opened (in the app: the Jobs tab, where the command is listed)') });
  useKeyboardMap({ runInBackground: background.fromKeyboard });
  const renderToolCall = useLayoutToolCalls();
  const chat = fake.conversations['conv-chat'];
  const board = fake.conversations['conv-board'];
  const send = (id: string) => (text: string) => log(`ui    send to ${id}: ${text.length} characters (not part of this fixture)`);

  return <BackgroundCallsContext.Provider value={background}>
    <Announcer />
    <div className="bgFixture">
      <header className="bgFixture__bar">
        <strong>Run in background</strong>
        <label><input type="checkbox" checked={narrow} onChange={(event) => setNarrow(event.target.checked)} /> Narrow shell</label>
        <label>Next press: <select value={fake.outcome} onChange={(event) => fake.setOutcome(event.target.value as PressOutcome)}>
          {Object.entries(OUTCOMES).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
        <button type="button" onClick={fake.finishNow}>Finish moved commands now</button>
        <span className="bgFixture__said" aria-hidden="true">{said}</span>
      </header>
      <ol className="bgFixture__log" aria-label="Decisions the app and host would log">{lines.map((line, index) => <li key={`${index}:${line}`}>{line}</li>)}</ol>
      <main className="bgFixture__body">
        <div className="layout bgFixture__chatShell" data-shell-mode={narrow ? 'compact' : 'wide'} data-narrow={narrow ? 'true' : 'false'}>
          <section className="bgFixture__chat" aria-label="Chat" data-focus-zone="chat">
            <div className="bgFixture__transcript"><TranscriptViewport key={chat.id} revision={transcriptRevision(chat.messages)}>
              <Transcript messages={chat.messages} renderToolCall={renderToolCall} parentConversationId={chat.id} assistantLabel="agent:prime:main" />
            </TranscriptViewport></div>
            <Composer onSend={send(chat.id)} onStop={() => fake.stop(chat.id)} inbox={inboxFor(chat.busy)} modelLabel="fixture-model" effortLevel={null} effortOverride=""
              effortSource="admin" accessTier={null} noHost={false} selectedRouteModel={FIXTURE_ROUTE} value={chat.draft} onValueChange={(text) => fake.setDraft(chat.id, text)}
              besideSend={<RunInBackgroundButton conversationId={chat.id} surface="chat" />} fieldNote={<RunInBackgroundNote conversationId={chat.id} />} />
          </section>
        </div>
        <section className="bgFixture__stage" aria-label="Board">
          <BoardPaneConversation inbox={inboxFor(board.busy)} noHost={false} renderToolCall={renderToolCall} onGiveBack={() => log('ui    Take off Board (not part of this fixture)')}
            onSend={send(board.id)} onStop={() => fake.stop(board.id)} onDraft={(text) => fake.setDraft(board.id, text)}
            view={{ id: board.id, title: board.title, note: null, messages: board.messages, draft: board.draft, images: [], modelLabel: 'fixture-model',
              selectedRouteModel: FIXTURE_ROUTE, agentId: 'agent:prime:main', waitingReply: null }} />
        </section>
      </main>
    </div>
  </BackgroundCallsContext.Provider>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<StrictMode><BackgroundFixture /></StrictMode>);
