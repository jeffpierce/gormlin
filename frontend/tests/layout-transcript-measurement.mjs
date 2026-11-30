// Mount the production Layout -> ChatSurface -> Transcript tree with a host-controller seam.
import { JSDOM } from 'jsdom';
import { performance } from 'node:perf_hooks';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
globalThis.getComputedStyle = dom.window.getComputedStyle.bind(dom.window);
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

let revision = 0, revisionLookups = 0;
const listeners = new Set();
globalThis.__layoutProbeSubscribe = (listener) => { listeners.add(listener); return () => listeners.delete(listener); };
globalThis.__layoutProbeGetRevision = () => revision;
globalThis.__layoutProbePublish = () => { revision += 1; for (const listener of listeners) listener(); };
globalThis.__layoutProbeRevisionLookups = () => revisionLookups;
const clientBase = {
  subscribeEvents: () => () => undefined, subscribeHostReady: () => () => undefined,
  uiEvent: async () => undefined, hostState: () => 'no-host', lastReady: () => null,
  hostDiagnostics: async () => ({ session_id: 'layout-probe', recent: { errors_after: 0, newest_seq: 0 } }),
  routePoolsList: async () => [],
  readChildResultCaptureRefusals: async () => ({ cursor_epoch: 'probe', refusals: [], has_more: false, through_sequence: 0 }),
  readChildResultLabel: () => undefined,
};
const client = new Proxy(clientBase, { get(target, key) { return key in target ? target[key] : () => Promise.resolve({}); } });
const coordinate = { conversation_id: 'probe', standing_agent_id: 'probe:agent', head_id: 'head', generation: 0 };
const host = {
  client, ready: null, activeReady: null, activeId: 'probe', selectedRouteModel: null, permissionTier: null, defaultPermissionTier: null,
  providerTopology: { view: { billing_lanes: [], routes: [], accounts: [], resources: [], config_revision: 0 }, refresh: async () => undefined },
  active: { coordinate, draft: '', frameLog: [], liveOperations: [], dispatches: [], messages: [], history: null, hydrated: true, branchNotice: null,
    modelChoiceInitialized: false, modelChoiceEffort: null, modelChoiceEffortOverride: '', modelChoiceEffortSource: 'none',
    modelChoiceInheritedEffort: '', modelChoiceInheritedSource: 'admin', modelChoiceRevision: 0, modelChoiceWindow: '', images: [] },
  messages: [], tabs: [], tabOrder: [], tabsSettled: true, catalog: [], conversations: {}, operations: [], counts: undefined,
  route: null, workspaceTarget: null, bindings: [], browserConversations: [], images: [], imageImportAvailable: false,
  hostState: 'no-host', modelChoiceSource: 'none', modelChoiceEffort: '', modelChoiceEffortOverride: '', modelChoiceEffortSource: 'none',
  modelChoiceInheritedEffort: '', modelChoiceInheritedSource: 'admin', modelChoiceRevision: 0, modelChoiceWindow: '',
  inbox: { chips: () => [], busy: () => false, stop: async () => undefined, detached: () => [], hasLocal: () => false },
  journal: { loadOlderHistory: async () => ({ items: [] }) },
  recoverableDrafts: [], unavailableTabs: [], windowStateError: '',
};
for (const name of ['refreshViews', 'select', 'setDraftFor', 'appendDraft', 'sendBrowserAsk', 'sendPreparedBrowserAnswer',
  'reconcileBrowserAnswerPrime', 'cancel', 'createForAgent', 'resume', 'promote', 'detach', 'duplicate', 'branch', 'dismissBranchNotice',
  'rename', 'archive', 'closeTab', 'selectRouteModel', 'setConversationEffort', 'setConversationWindow', 'refreshTranscript',
  'refreshHistory', 'retryWindowState', 'retrySavedTab', 'refreshChatModels', 'captureImageChooser', 'addImageFiles', 'removeImage',
  'retryImage', 'mute']) host[name] = async () => undefined;
host.create = async () => undefined;
host.send = () => null;
host.setDraft = (draft) => { host.active.draft = draft; };
globalThis.__layoutProbeHost = host;

const plugin = {
  name: 'layout-transcript-probe-seams',
  enforce: 'pre',
  resolveId(source, importer) {
    if (source === './useConversationControllers' && importer?.replaceAll('\\', '/').endsWith('/src/shell/Layout.tsx')) return '\0layout-probe-host';
  },
  load(id) {
    if (id === '\0layout-probe-host') return `import { useSyncExternalStore } from 'react';
      export function useConversationControllers() {
        useSyncExternalStore(globalThis.__layoutProbeSubscribe, globalThis.__layoutProbeGetRevision, globalThis.__layoutProbeGetRevision);
        return globalThis.__layoutProbeHost;
      }`;
  },
  transform(code, id) {
    if (!id.replaceAll('\\', '/').endsWith('/src/shell/layoutTranscriptPresentation.ts')) return;
    revisionLookups = 0;
    return code.replace("export { transcriptRevision } from './transcriptRevision';",
      "import { transcriptRevision as baseTranscriptRevision } from './transcriptRevision'; export function transcriptRevision(messages) { globalThis.__layoutProbeRevisionCalls = (globalThis.__layoutProbeRevisionCalls ?? 0) + 1; return baseTranscriptRevision(messages); }");
  },
};
const vite = await createServer({ configFile: false, plugins: [plugin], server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
try {
  const React = await import('react');
  const { act } = React;
  const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
  const transcriptBody = Transcript.type;
  let transcriptRenders = 0;
  Transcript.type = (props) => { transcriptRenders += 1; return transcriptBody(props); };
  const { Layout } = await vite.ssrLoadModule('/src/shell/Layout.tsx');
  const { mergeControllerFrames, newController } = await vite.ssrLoadModule('/src/shell/conversationControllerState.ts');
  const { createRoot } = await import('react-dom/client');
  const { flushSync } = await import('react-dom');
  const root = createRoot(document.getElementById('root'));
  const h = React.createElement;
  const rows = (turns) => Array.from({ length: turns * 2 }, (_, index) => ({ id: `message-${index}`, role: 'user',
    segments: [{ kind: 'text', id: `text-${index}`, text: `Message ${index}` }] }));
  let controller = newController(coordinate, null, 'Probe');
  await act(async () => { flushSync(() => root.render(h(Layout))); await new Promise((resolve) => setTimeout(resolve, 100)); });
  const results = [];
  const scenarios = [
    ['keystroke in composer draft', () => host.setDraft('typed locally')],
    ['usage push (as_of only)', () => globalThis.__layoutProbePublish()],
    ['usage push (real change, modal closed)', () => globalThis.__layoutProbePublish()],
    ['goal reply unchanged', () => globalThis.__layoutProbePublish()],
    ['goal reply changed', () => globalThis.__layoutProbePublish()],
    ['child-result fragment refresh', () => globalThis.__layoutProbePublish()],
    ['no-op frame reply', () => { controller = mergeControllerFrames(controller, []); globalThis.__layoutProbePublish(); }],
  ];
  for (const turns of [50, 500, 2000]) {
    host.messages = rows(turns); host.active.messages = host.messages; controller = newController(coordinate, null, 'Probe');
    await act(async () => { flushSync(() => globalThis.__layoutProbePublish()); });
    for (const [name, run] of scenarios) {
      transcriptRenders = 0;
      globalThis.__layoutProbeRevisionCalls = 0;
      const start = performance.now();
      await act(async () => { run(); await Promise.resolve(); });
      const revisionLookups = globalThis.__layoutProbeRevisionCalls;
      results.push({ turns, update: name, revisionLookups, transcriptRenders, ms: (performance.now() - start).toFixed(3) });
      if (revisionLookups !== 0 || transcriptRenders !== 0) throw new Error(`${name} changed transcript revision/render state at ${turns} turns`);
    }
    transcriptRenders = 0; globalThis.__layoutProbeRevisionCalls = 0;
    const start = performance.now();
    host.messages = host.messages.map((message, index) => index === host.messages.length - 1
      ? { ...message, segments: [{ ...message.segments[0], text: 'Actual changed transcript content' }] } : message);
    host.active.messages = host.messages;
    await act(async () => { globalThis.__layoutProbePublish(); await Promise.resolve(); });
    const revisionLookups = globalThis.__layoutProbeRevisionCalls;
    results.push({ turns, update: 'real transcript content change', revisionLookups, transcriptRenders, ms: (performance.now() - start).toFixed(3) });
    if (revisionLookups !== 1 || transcriptRenders !== 1) throw new Error(`real transcript content failed to update at ${turns} turns`);
  }
  console.log('Production Layout -> ChatSurface -> Transcript mounted; host subscription seam triggers shaped parent updates.');
  console.table(results);
  await act(async () => { flushSync(() => root.unmount()); });
} finally {
  await vite.close();
  dom.window.close();
}
