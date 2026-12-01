// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { useState, useSyncExternalStore } from 'react';
import { createRoot } from 'react-dom/client';
import { Transcript, type TranscriptMessage } from '../../../src/shell/Transcript';
import { TranscriptViewport } from '../../../src/shell/TranscriptViewport';
import { transcriptRevision } from '../../../src/shell/transcriptRevision';
import { createUIEventReporter } from '../../../src/diagnostic/uiEvent';
import './chatscroll-fixture.css';

// The app's UI events (DEBUG included) go to the console here, where the witness reads them.
createUIEventReporter(async (event) => { console.debug('ui-event', JSON.stringify(event)); });

/**
 * Two long conversations (Assistant, Prime) in one chat surface, switched the
 * way ChatSurface switches them: the TranscriptViewport is keyed by the
 * conversation id, so a switch unmounts one transcript and mounts the other.
 * window.chatscroll drives switches, streaming and older-history prepends and
 * reports where the viewport is (first visible row id, its offset, distance
 * from the bottom) as JSON for tests/chatscroll-witness.mjs.
 */
interface Conversation { id: string; title: string; messages: TranscriptMessage[]; prependCount: number; older: number }

const WORDS = 'the transcript keeps its place when you switch between chats and come back to read where you were'.split(' ');
function body(seed: number, length: number): string {
  const parts: string[] = [];
  for (let paragraph = 0; paragraph < 1 + (seed % 4); paragraph += 1) {
    const words = Array.from({ length: length + ((seed * 7 + paragraph * 13) % 60) }, (_, i) => WORDS[(seed + i * 3 + paragraph) % WORDS.length]);
    parts.push(words.join(' ') + '.');
  }
  if (seed % 5 === 0) parts.push('```\nconst row = ' + seed + ';\nconsole.log(row);\n```');
  return parts.join('\n\n');
}
function message(conversation: string, index: number, prefix = 'm'): TranscriptMessage {
  return { id: `${conversation}-${prefix}${index}`, role: index % 2 ? 'assistant' : 'user',
    segments: [{ kind: 'text', id: `${conversation}-${prefix}${index}-s`, text: `${conversation} ${prefix}${index}: ${body(index + conversation.length, index % 2 ? 40 : 8)}` }] };
}
const conversations: Record<string, Conversation> = {
  assistant: { id: 'assistant', title: 'Assistant', messages: Array.from({ length: 120 }, (_, i) => message('assistant', i)), prependCount: 0, older: 0 },
  prime: { id: 'prime', title: 'Prime', messages: Array.from({ length: 140 }, (_, i) => message('prime', i)), prependCount: 0, older: 0 },
};
let active = 'assistant';
let version = 0;
const listeners = new Set<() => void>();
const publish = () => { version += 1; listeners.forEach((listener) => listener()); };

function scroller(): HTMLElement | null { return document.querySelector<HTMLElement>('.transcriptViewport__scroller'); }
function position() {
  const element = scroller();
  if (!element) return null;
  const top = element.getBoundingClientRect().top;
  const row = [...element.querySelectorAll<HTMLElement>('[data-transcript-row-id]')]
    .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)
    .find((candidate) => candidate.getBoundingClientRect().bottom > top);
  const conversation = conversations[active];
  return { conversation: active, anchor_id: row?.dataset.transcriptRowId ?? '', anchor_offset: row ? Math.round(row.getBoundingClientRect().top - top) : 0,
    distance_from_bottom: Math.round(element.scrollHeight - element.scrollTop - element.clientHeight), scroll_top: Math.round(element.scrollTop),
    scroll_height: element.scrollHeight, client_height: element.clientHeight, messages: conversation.messages.length, first_id: conversation.messages[0]?.id ?? '', last_id: conversation.messages.at(-1)?.id ?? '',
    last_visible: [...element.querySelectorAll<HTMLElement>('[data-transcript-row-id]')].some((node) => node.dataset.transcriptRowId === conversation.messages.at(-1)?.id
      && node.getBoundingClientRect().bottom <= top + element.clientHeight + 2) };
}
const api = {
  switchTo(id: string) { active = id; publish(); },
  /** A streamed delta into the last assistant reply of a conversation, or a new reply. */
  stream(id: string, newMessage: boolean) {
    const conversation = conversations[id];
    if (newMessage) conversation.messages = [...conversation.messages, message(id, conversation.messages.length, 'live')];
    else conversation.messages = conversation.messages.map((item, index, all) => index === all.length - 1
      ? { ...item, segments: [{ ...item.segments[0], text: `${(item.segments[0] as { text: string }).text} more streamed words arrive` } as never] } : item);
    publish();
  },
  prepend(id: string) {
    const conversation = conversations[id];
    conversation.older += 1;
    conversation.messages = [...Array.from({ length: 20 }, (_, i) => message(id, i, `older${conversation.older}-`)), ...conversation.messages];
    conversation.prependCount += 1;
    publish();
  },
  position,
};
(window as unknown as { chatscroll: typeof api }).chatscroll = api;

function ChatscrollFixture() {
  useSyncExternalStore((listener) => { listeners.add(listener); return () => listeners.delete(listener); }, () => version);
  const [width, setWidth] = useState(760);
  const conversation = conversations[active];
  (window as unknown as { setChatWidth: (value: number) => void }).setChatWidth = setWidth;
  const history = { hasOlder: true, loading: false, failure: null, prependCount: conversation.prependCount,
    load: async () => api.prepend(conversation.id), refresh: async () => undefined };
  return <div className="csFixture">
    <nav className="csFixture__tabs" aria-label="Conversations">
      {Object.values(conversations).map((item) => <button key={item.id} type="button" aria-pressed={item.id === active} onClick={() => api.switchTo(item.id)}>{item.title}</button>)}
    </nav>
    <div className="layout csFixture__chat" data-shell-mode="wide" style={{ width }}>
      <TranscriptViewport key={`${conversation.id}:attachment-${conversation.id}`} positionKey={conversation.id} olderHistory={history} revision={transcriptRevision(conversation.messages)}>
        <Transcript messages={conversation.messages} renderToolCall={() => null} parentConversationId={conversation.id} assistantLabel={`agent:${conversation.id}`} />
      </TranscriptViewport>
    </div>
  </div>;
}

const root = document.getElementById('root');
if (root === null) throw new Error('The fixture root element is missing.');
createRoot(root).render(<ChatscrollFixture />);
