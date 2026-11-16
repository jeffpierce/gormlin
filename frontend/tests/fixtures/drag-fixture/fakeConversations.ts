import { useCallback, useEffect, useRef, useState } from 'react';
import type { ShellMessage } from '../../../src/shell/transcriptModel';

/** A conversation held in this page only: no host, no saved state. */
export interface FakeConversation {
  readonly id: string;
  readonly title: string;
  readonly messages: readonly ShellMessage[];
  readonly draft: string;
}

const say = (id: string, role: 'user' | 'assistant', text: string): ShellMessage => ({ id, role, segments: [{ kind: 'text', id: `${id}:text`, text }] });

const SEED: Readonly<Record<string, FakeConversation>> = {
  'c-main': { id: 'c-main', title: 'Main', draft: '', messages: [
    say('m-1', 'user', 'What is left before the build goes out?'),
    say('m-2', 'assistant', 'Two things: the session index rotation, and the release notes. The index change is waiting for review on the Board.'),
  ] },
  'c-index': { id: 'c-index', title: 'Rotate the session index', draft: '', messages: [
    say('i-1', 'user', 'Rotate the session index without losing the open sessions.'),
    say('i-2', 'assistant', 'Done in three files. The old index is kept until the new one has been read back once.'),
  ] },
  'c-notes': { id: 'c-notes', title: 'Release notes', draft: '', messages: [
    say('n-1', 'user', 'Draft the release notes from the merged changes.'),
    say('n-2', 'assistant', 'Here is a first draft, grouped by what a person sees change.'),
  ] },
};

const REPLY = 'Seen. This reply arrives a word at a time, so the Board pane and the chat column can be watched filling together.';

/** Fake conversations whose replies stream in, so a pane showing one can be watched updating. */
export function useFakeConversations() {
  const [conversations, setConversations] = useState<Readonly<Record<string, FakeConversation>>>(SEED);
  const timers = useRef(new Set<number>());
  useEffect(() => () => { for (const timer of timers.current) window.clearInterval(timer); }, []);
  const update = useCallback((id: string, change: (item: FakeConversation) => FakeConversation) => {
    setConversations((all) => all[id] === undefined ? all : { ...all, [id]: change(all[id]) });
  }, []);
  const setDraft = useCallback((id: string, draft: string) => update(id, (item) => ({ ...item, draft })), [update]);
  const send = useCallback((id: string, text: string) => {
    const stamp = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
    const words = REPLY.split(' ');
    let shown = 1;
    update(id, (item) => ({ ...item, draft: '', messages: [...item.messages, say(`u-${stamp}`, 'user', text), say(`a-${stamp}`, 'assistant', words[0])] }));
    const timer = window.setInterval(() => {
      shown += 1;
      update(id, (item) => ({ ...item, messages: item.messages.map((message) => message.id === `a-${stamp}` ? say(message.id, 'assistant', words.slice(0, shown).join(' ')) : message) }));
      if (shown >= words.length) { window.clearInterval(timer); timers.current.delete(timer); }
    }, 140);
    timers.current.add(timer);
  }, [update]);
  return { conversations, setDraft, send };
}
