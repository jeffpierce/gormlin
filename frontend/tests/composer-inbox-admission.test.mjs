import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { Composer } = await vite.ssrLoadModule('/src/shell/Composer.tsx');
const { newController } = await vite.ssrLoadModule('/src/shell/conversationControllerState.ts');
const { useConversationInbox } = await vite.ssrLoadModule('/src/shell/useConversationInbox.ts');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');

function makeController(accepted) {
  return { id: 'chat', draft: 'latest message', selectedRouteModel: accepted ? { vendor_model_id: 'model', execution_mode: 'ordinary' } : null,
    modelChoiceInitialized: accepted, images: [], inbox: [], operations: [], localOperations: [], liveOperations: [],
    attachment: null, hydrated: false, coordinate: { conversation_id: 'chat', standing_agent_id: 'agent', head_id: 'head', generation: 0 } };
}

function mount(accepted, announce) {
  const initial = makeController(accepted);
  const controller = { ...newController(initial.coordinate, null, 'Chat'), ...initial };
  const current = { current: { chat: controller } };
  const activeID = { current: 'chat' };
  const journal = { current, controllers: {}, mutate(id, update) { current.current[id] = update(current.current[id]); }, poll: async () => undefined };
  const client = { subscribeEvents: () => () => undefined, uiEvent: async () => undefined,
    conversationInboxRemove: async () => { throw { code: 'ERR-PROTOCOL-UNQUALIFIED', cause_type: 'target-not-found', message: 'Gone' }; },
    conversationInboxSubmit: async (id, itemID, content) => ({ item_id: itemID, conversation_id: id, content, state: 'pending', revision: 0, arrival_sequence: 1 }),
  };
  const ref = React.createRef();
  function App() {
    const inbox = useConversationInbox(client, journal, activeID, announce, 0);
    React.useImperativeHandle(ref, () => ({
      refuseWithUnselectedModel() { current.current.chat = { ...current.current.chat, modelChoiceInitialized: true, selectedRouteModel: null }; },
      inbox, chat: () => current.current.chat,
      draft() { return current.current.chat.draft; },
    }), [inbox]);
    return React.createElement(Composer, { ref: undefined, modelLabel: 'Model', effortLevel: null, effortOverride: '', effortSource: 'fallback',
      accessTier: null, noHost: false, defaultValue: controller.draft, modelChoicePending: !accepted, selectedRouteModel: accepted ? controller.selectedRouteModel : null,
      onValueChange(text) { current.current.chat.draft = text; }, onSend(text, interrupt) { return inbox.send(text, interrupt); } });
  }
  const root = createRoot(document.getElementById('root'));
  flushSync(() => root.render(React.createElement(App)));
  return { root, ref, input: () => document.querySelector('[contenteditable="true"], textarea'), send: () => {
    const button = document.querySelector('button[aria-label="Send message"]');
    assert.ok(button, 'the actual Composer Send button is mounted');
    flushSync(() => button.click());
  } };
}

test('manual take-back does not duplicate a missing or delivered message', async () => {
  const item = { item_id: 'm', conversation_id: 'chat', state: 'pending', content: { blocks: [{ type: 'text', text: 'queued' }] } };
  for (const delivered of [false, true]) {
    const announcements = [];
    let view;
    await act(async () => { view = mount(true, (_, text) => announcements.push(text)); });
    try {
      const chat = view.ref.current.chat();
      chat.inbox = [{ ...item, item_id: delivered ? 'm' : 'other', state: 'delivered' }];
      await act(async () => view.ref.current.inbox.restore({ item, held: false }, 'queued'));
      assert.equal(view.ref.current.draft(), 'latest message');
      assert.equal(announcements.at(-1), delivered ? 'This message was already delivered.'
        : 'This message is no longer queued. It may already have been delivered.');
      assert.ok(view.ref.current.chat().notices[0].segments[0].toolCall.message.endsWith('\nqueued'));
    } finally { await act(async () => view.root.unmount()); }
  }
});

test('real Composer and inbox hook preserve a refused draft and clear an admitted send', async () => {
  try {
    let refused, accepted;
    await act(async () => {
      refused = mount(false);
      refused.ref.current.refuseWithUnselectedModel();
      refused.send();
    });
    assert.equal(refused.ref.current.draft(), 'latest message');
    const refusedField = refused.input();
    assert.ok(refusedField);
    assert.equal(refusedField instanceof dom.window.HTMLTextAreaElement ? refusedField.value : refusedField.textContent, 'latest message');
    await act(async () => { flushSync(() => refused.root.unmount()); });

    await act(async () => {
      accepted = mount(true);
      accepted.send();
      await new Promise((resolve) => setImmediate(resolve));
    });
    assert.equal(accepted.ref.current.draft(), '');
    const acceptedField = accepted.input();
    assert.ok(acceptedField);
    assert.equal(acceptedField instanceof dom.window.HTMLTextAreaElement ? acceptedField.value : acceptedField.textContent, '');
    await act(async () => { flushSync(() => accepted.root.unmount()); });
  } finally {
    await vite.close();
    dom.window.close();
  }
});
