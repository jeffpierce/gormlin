// An artifact created in the live turn: text-like ones open in the Board slot only when that slot is showing,
// otherwise they put a badge on the Artifacts tab; nothing ever moves the operator to another stage.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { useArtifactSurfaceOwner } = await vite.ssrLoadModule('/src/artifacts/useArtifactSurfaceOwner.ts');
const diagnostics = await vite.ssrLoadModule('/src/diagnostic/metadataRing.ts');
test.after(() => vite.close());

const digest = 'd'.repeat(64);
const receipt = (family, id = 'a'.repeat(32)) => ({
  schema: 'gormlin.artifact.receipt.v1', id, version: 1, title: `A ${family}`, family, media_type: 'text/plain', filename: `f.${family}`, digest, size: 9,
  uri: `gormlin-objects://sha256/dd/dd/${digest}`, conversation: 'conv', author_agent: 'a', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
});
const call = (toolCallId, status, family) => ({
  id: toolCallId, notice: undefined, segments: [{ kind: 'tool-call', id: toolCallId, toolCall: {
    kind: 'live-tool-call', toolCallId, name: 'artifact', status, completedAt: status === 'done' ? new Date().toISOString() : undefined,
    blocks: status === 'done' ? [{ kind: 'json', text: JSON.stringify(receipt(family, toolCallId.padEnd(32, '0'))) }] : [] } }],
});
const requests = { listArtifacts: async () => ({ ok: true, receipts: [], total: 0 }), readArtifact: async () => ({ ok: false, receipts: [] }),
  previewArtifact: async () => ({ ok: false }), openArtifactExternal: async () => ({ ok: false }), revealArtifact: async () => ({ ok: false }) };
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

async function drive({ stageTab, slot, steps, activeId = 'conv', chatShown = false }) {
  const root = createRoot(document.getElementById('root'));
  const opened = []; let latest;
  function Probe({ messages }) {
    latest = useArtifactSurfaceOwner({ requests, activeId, messages, stageTab, chatShown, openStage: (tab) => opened.push(tab) });
    React.useEffect(() => (slot ? latest.value.registerSlot() : undefined), []);
    return null;
  }
  for (const messages of steps) { await act(async () => { root.render(React.createElement(Probe, { messages })); await settle(); }); }
  const out = { badge: latest.badge, selection: latest.value.selection, opened, revision: latest.value.revision, boardSlotVisible: latest.value.boardSlotVisible };
  await act(async () => { root.unmount(); });
  return out;
}

test('a text artifact made while Jobs is in front badges the Artifacts tab and moves nothing', async () => {
  const before = diagnostics.readDiagnosticMetadata().length;
  const out = await drive({ stageTab: 'jobs', slot: true, steps: [[call('t1', 'running')], [call('t1', 'done', 'markdown')]] });
  assert.equal(out.badge, 1);
  assert.deepEqual(out.opened, []);
  assert.equal(out.selection.cause, 'auto_open_deferred');
  assert.equal(out.revision, 1);
  const decisions = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.auto_open');
  assert.equal(decisions.at(-1).fields.decision, 'badge_on_artifacts_tab');
});

test('a text artifact made while Board shows its review slot opens in the slot, with no badge and no stage change', async () => {
  const out = await drive({ stageTab: 'board', slot: true, steps: [[call('t2', 'running')], [call('t2', 'done', 'code')]] });
  assert.equal(out.boardSlotVisible, true);
  assert.equal(out.badge, 0);
  assert.deepEqual(out.opened, []);
  assert.equal(out.selection.cause, 'auto_open_board_slot');
});

test('Board in front but its slot hidden (single layout) is a badge, not an open', async () => {
  const out = await drive({ stageTab: 'board', slot: false, steps: [[call('t3', 'running')], [call('t3', 'done', 'text')]] });
  assert.equal(out.boardSlotVisible, false);
  assert.equal(out.badge, 1);
  assert.deepEqual(out.opened, []);
});

test('the compact chat hides every stage, so a text artifact badges even with Board selected', async () => {
  const out = await drive({ stageTab: 'board', slot: true, chatShown: true, steps: [[call('t4', 'running')], [call('t4', 'done', 'markdown')]] });
  assert.equal(out.badge, 1);
});

test('families chat draws itself open nothing; history and finished-on-load calls open nothing; the Artifacts tab keeps its reader\'s place', async () => {
  assert.deepEqual((await drive({ stageTab: 'jobs', slot: true, steps: [[call('t5', 'running')], [call('t5', 'done', 'svg')]] })).badge, 0);
  const history = await drive({ stageTab: 'jobs', slot: true, steps: [[call('t6', 'done', 'markdown')]] });
  assert.equal(history.badge, 0); assert.equal(history.selection, null);
  const reading = await drive({ stageTab: 'artifacts', slot: true, steps: [[call('t7', 'running')], [call('t7', 'done', 'markdown')]] });
  assert.equal(reading.badge, 0); assert.equal(reading.selection, null); assert.equal(reading.revision, 1);
});

test('an explicit Open selects the artifact and asks for the Artifacts tab, once', async () => {
  const root = createRoot(document.getElementById('root'));
  const opened = []; let latest;
  function Probe() { latest = useArtifactSurfaceOwner({ requests, activeId: 'conv', messages: [], stageTab: 'board', chatShown: false, openStage: (tab) => opened.push(tab) }); return null; }
  await act(async () => { root.render(React.createElement(Probe)); await settle(); });
  const before = diagnostics.readDiagnosticMetadata().length;
  await act(async () => { latest.value.openInTab(receipt('pdf')); await settle(); });
  assert.deepEqual(opened, ['artifacts']);
  assert.equal(latest.value.selection.receipt.family, 'pdf');
  const events = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.opened');
  assert.equal(events.length, 1);
  assert.equal(events[0].level, 'info');
  assert.equal(events[0].fields.cause, 'open_click');
  assert.equal(events[0].fields.id, receipt('pdf').id);
  await act(async () => { root.unmount(); });
});
