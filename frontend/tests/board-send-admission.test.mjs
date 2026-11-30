// A Board pane's send reports the host's admission to the composer: a refused send (null) keeps the
// text in the editor and in the shared draft; an admitted send queues the current text and clears both.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { useBoardPanes } = await vite.ssrLoadModule('/src/shell/useBoardPanes.tsx');
const { useConversationDraftStore } = await vite.ssrLoadModule('/src/shell/useConversationDraftStore.ts');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

test('the mounted Board keeps the shared draft when the host refuses a send and queues the current text when it admits one', async () => {
  const root = createRoot(document.getElementById('root'));
  const sends = [];
  let admission = null;
  let drafts;
  function BoardProbe() {
    const conversation = { id: 'chat', title: 'Chat', draft: 'keep me', attachment: {}, hydrated: true, messages: [], images: [], operations: [], liveOperations: [], dispatches: [], frameLog: [],
      selectedRouteModel: { pool_id: '', vendor_model_id: 'model-1' }, modelChoiceInitialized: true, coordinate: { standing_agent_id: 'agent:prime:main' } };
    const current = React.useRef({ chat: conversation });
    drafts = useConversationDraftStore(current, (id, update) => { const item = current.current[id]; if (item) current.current[id] = update(item); });
    const host = { hostState: 'ready', ready: null, tabsSettled: true, tabOrder: ['chat'], tabs: [{ id: 'chat', title: 'Chat' }], conversations: current.current,
      client: { uiEvent: async () => undefined }, journal: { loadOlderHistory: async () => undefined }, refreshHistory: () => undefined,
      loadBrowserConversation: async () => undefined, removeImage: () => undefined, create: async () => undefined,
      inbox: { chips: () => [], busy: () => false, interrupt: () => undefined, escape: () => false, stop: async () => undefined },
      draftStore: (id) => drafts.storeFor(id), setDraftFor: (id, text) => drafts.setDraft(id, text),
      send: (text, interrupt, intent, id) => { sends.push({ text, id }); return admission; } };
    const panes = useBoardPanes({ host, compact: false, stageTab: 'board', openStage: () => undefined, announce: () => undefined, renderToolCall: () => null, modelOptions: [] });
    return panes.context.renderConversation('chat', () => undefined);
  }
  const editorText = () => document.querySelector('#root [contenteditable="true"]').textContent;
  const sendButton = () => document.querySelector('#root button[aria-label="Send message"]');
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(BoardProbe))); await settle(); });
    assert.equal(editorText(), 'keep me', 'the Board composer shows the shared draft');
    assert.equal(sendButton().disabled, false, 'the shaped host leaves Send enabled');

    await act(async () => { sendButton().click(); await settle(); });
    assert.deepEqual(sends, [{ text: 'keep me', id: 'chat' }], 'the refused send reached the host once with the draft');
    assert.equal(editorText(), 'keep me', 'a refused Board send keeps the text in the editor');
    assert.equal(drafts.storeFor('chat').getSnapshot(), 'keep me', 'a refused Board send keeps the shared draft');

    admission = 'item-1';
    await act(async () => { drafts.setDraft('chat', 'edited after the refusal'); await settle(); });
    assert.equal(editorText(), 'edited after the refusal');
    await act(async () => { sendButton().click(); await settle(); });
    assert.deepEqual(sends[1], { text: 'edited after the refusal', id: 'chat' }, 'an admitted send queues the current text');
    assert.equal(sends.length, 2);
    assert.equal(editorText(), '', 'an admitted Board send clears the editor');
    assert.equal(drafts.storeFor('chat').getSnapshot(), '', 'an admitted Board send clears the shared draft');
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close();
    dom.window.close();
  }
});
