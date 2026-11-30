// Mount the production ChatSurface and Transcript at realistic transcript sizes.
import { JSDOM } from 'jsdom';
import { performance } from 'node:perf_hooks';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
try {
  const React = await import('react');
  const { act } = React;
  const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
  let transcriptRenders = 0;
  const transcriptBody = Transcript.type;
  Transcript.type = (props) => { transcriptRenders += 1; return transcriptBody(props); };
  const { ChatSurface } = await vite.ssrLoadModule('/src/shell/ChatSurface.tsx');
  const { useChildResultNavigation } = await vite.ssrLoadModule('/src/shell/useChildResultNavigation.tsx');
  const { newController, mergeControllerFrames } = await vite.ssrLoadModule('/src/shell/conversationControllerState.ts');
  const { transcriptRevision } = await vite.ssrLoadModule('/src/shell/transcriptRevision.ts');
  const { createRoot } = await import('react-dom/client');
  const { flushSync } = await import('react-dom');
  const h = React.createElement, noop = () => undefined, promise = async () => undefined;
  const coordinate = { conversation_id: 'probe', standing_agent_id: 'probe:agent', head_id: 'head', generation: 0 };
  const client = {
    subscribeEvents: () => () => undefined, subscribeHostReady: () => () => undefined, uiEvent: async () => undefined,
    readChildResultCaptureRefusals: async () => ({ cursor_epoch: 'probe', refusals: [], has_more: false, through_sequence: 0 }),
    readChildResultLabel: () => undefined,
  };
  const host = {
    activeId: 'probe', active: { coordinate, draft: '', liveOperations: [], history: null, hydrated: true, branchNotice: null,
      modelChoiceInitialized: false, dispatches: [], frameLog: [], snapshotSequence: 0, messages: [], attachment: null }, activeReady: null, ready: null, messages: [], tabs: [], catalog: [], operations: [],
    inbox: { chips: () => [], busy: () => false, stop: promise, detached: () => [], hasLocal: () => false }, client,
    journal: { loadOlderHistory: async () => ({ items: [] }) }, providerTopology: { view: { billing_lanes: [] } }, images: [], hostState: 'no-host',
    imageImportAvailable: false, modelChoiceSource: 'none', chatModelsError: null, tabsSettled: true, windowStateError: '', unavailableTabs: [],
    recoverableDrafts: [], resume: promise, appendDraft: () => true,
    setDraft: noop, send: () => null, create: promise, detach: () => Promise.resolve(), duplicate: () => Promise.resolve(), mute: () => Promise.resolve(),
    branch: () => Promise.resolve(), select: noop, dismissBranchNotice: noop, retryImage: noop, refreshHistory: promise, refreshTranscript: promise,
    retryWindowState: promise, retrySavedTab: promise, refreshChatModels: promise, captureImageChooser: () => null, addImageFiles: () => '', removeImage: noop,
  };
  const modelPicker = { options: [], load: promise, refreshAuto: noop, error: null, inventoryRefreshNotice: null, choiceError: null,
    preferenceReason: undefined, selectedReady: false, choose: noop, manualRoutes: [], chooseManual: noop, busy: false, loading: false, autoNeedsSetup: false };
  const usageOpen = noop, usage = { stripProps: { todayInput: 0, todayOutput: 0, todayCost: '$0.00' }, open: usageOpen, triggerRef: { current: null } };
  const controlPanels = { onOpenPolicyPark: noop, onOpenAdmin: noop, onOpenRun: noop, inlineReview: null };
  const effortMutation = { apply: noop, busy: false, error: null };
  const effortOptions = [];
  const imageInput = undefined;
  const ref = React.createRef();
  let controller = newController(coordinate, null, 'Probe');
  const rows = (turns) => Array.from({ length: turns * 2 }, (_, index) => ({ id: `message-${index}`, role: 'user',
    segments: [{ kind: 'text', id: `text-${index}`, text: `Message ${index}` }] }));
  function Probe() {
    const [, bump] = React.useState(0);
    const [usageState, setUsageState] = React.useState(usage);
    const runConversationAction = React.useCallback((action) => { void action.catch(noop); }, []);
    const openConversation = React.useCallback(async () => undefined, []);
    const childNavigation = useChildResultNavigation(client, 'probe', openConversation);
    React.useImperativeHandle(ref, () => ({
      key() { bump((value) => value + 1); },
      usageTimestamp() { setUsageState((current) => ({ ...current, ambientTodayReply: { as_of: 'new', live: { as_of: 'new' } } })); },
      usageChange() { setUsageState((current) => ({ ...current, stripProps: { ...current.stripProps, todayInput: 42 } })); },
      goalUpdate() { bump((value) => value + 1); }, childUpdate() { bump((value) => value + 1); },
      noOpFrame() { controller = mergeControllerFrames(controller, []); bump((value) => value + 1); },
      contentChange() { host.messages = host.messages.map((message, index) => index === host.messages.length - 1
        ? { ...message, segments: [{ ...message.segments[0], text: 'Actual changed transcript content' }] } : message); bump((value) => value + 1); },
    }), [usageState, childNavigation]);
    return h(ChatSurface, { compact: true, host, runConversationAction, repository: { open: noop, dialog: null }, workflowError: null, linkError: null,
      pasteError: null, setPasteError: noop, announce: noop, modelPicker, usage: usageState, effortMutation, controlPanels, childNavigation,
      transcriptContentRevision: transcriptRevision(host.messages), renderToolCall: noop, openTranscriptLink: noop, effectiveRouteChoice: null,
      modelChip: 'Model', effortLevel: null, effortOverride: '', effortSource: 'fallback', effortOptions, accessTier: null,
      defaultPermissionTier: null, openStage: noop, openConversation, imageInput });
  }
  const root = createRoot(document.getElementById('root'));
  const results = [];
  const scenarios = [
    ['keystroke-shaped composer update', () => ref.current.key()],
    ['usage push (as_of only)', () => ref.current.usageTimestamp()],
    ['usage push (real change, modal closed)', () => ref.current.usageChange()],
    ['goal reply unchanged', () => ref.current.goalUpdate()], ['goal reply changed', () => ref.current.goalUpdate()],
    ['child-result fragment refresh', () => ref.current.childUpdate()], ['no-op frame reply', () => ref.current.noOpFrame()],
  ];
  for (const turns of [50, 500, 2000]) {
    host.messages = rows(turns); controller = newController(coordinate, null, 'Probe');
    await act(async () => { flushSync(() => root.render(h(Probe))); await new Promise((resolve) => setTimeout(resolve, 25)); });
    for (const [name, run] of scenarios) {
      transcriptRenders = 0;
      const start = performance.now();
      await act(async () => { flushSync(run); });
      results.push({ turns, update: name, transcriptRenders, ms: (performance.now() - start).toFixed(3) });
    }
    transcriptRenders = 0;
    const start = performance.now();
    await act(async () => { flushSync(() => ref.current.contentChange()); });
    results.push({ turns, update: 'real transcript content change', transcriptRenders, ms: (performance.now() - start).toFixed(3) });
  }
  console.log('Production ChatSurface and Transcript mounted with Layout-shaped props; unrelated updates reuse Transcript props.');
  console.table(results);
  await act(async () => { flushSync(() => root.unmount()); });
} finally {
  await vite.close();
  dom.window.close();
}
