import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const source = await readFile(new URL('./startupPanel.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { startupPanel, startupPanelFields, closeNeedsBrowserSurface } =
  await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);

test('a saved Browser stage with the chat tab off opens on chat (the 0.1.283 report)', () => {
  const saved = { stageTab: 'browser', compactChat: false, chatCollapsed: false };
  const chosen = startupPanel(saved);
  assert.equal(chosen.panel, 'chat');
  assert.equal(chosen.compactChat, true);
  assert.equal(chosen.chatCollapsed, false);
  assert.notEqual(chosen.stageTab, 'browser');
  assert.equal(chosen.overrode, true);
  assert.equal(chosen.cause, 'startup_always_chat');
});

test('a saved Browser stage in the wide layout does not mount the browser before the chat paints', () => {
  const chosen = startupPanel({ stageTab: 'browser', compactChat: true, chatCollapsed: false });
  assert.equal(chosen.stageTab, 'board');
  assert.equal(chosen.overrode, true);
});

test('a hidden chat pane is shown again at startup', () => {
  const chosen = startupPanel({ stageTab: 'jobs', compactChat: true, chatCollapsed: true });
  assert.equal(chosen.chatCollapsed, false);
  assert.equal(chosen.stageTab, 'jobs');
  assert.equal(chosen.overrode, true);
});

test('every saved stage opens on chat; only Browser changes the stage shown beside it', () => {
  for (const stageTab of ['board', 'jobs', 'admin', 'teams']) {
    for (const compactChat of [true, false]) {
      const chosen = startupPanel({ stageTab, compactChat, chatCollapsed: false });
      assert.equal(chosen.panel, 'chat');
      assert.equal(chosen.compactChat, true);
      assert.equal(chosen.stageTab, stageTab);
      assert.equal(chosen.overrode, !compactChat);
    }
  }
});

test('nothing to override is logged as such', () => {
  const saved = { stageTab: 'board', compactChat: true, chatCollapsed: false };
  const chosen = startupPanel(saved);
  assert.equal(chosen.overrode, false);
  assert.deepEqual(startupPanelFields(saved, chosen), {
    panel: 'chat', overrode_saved: false, saved_stage_tab: 'board', saved_compact_chat: true, saved_chat_collapsed: false, stage_tab: 'board',
  });
});

test('the log fields say what was saved and what opened', () => {
  const saved = { stageTab: 'browser', compactChat: false, chatCollapsed: false };
  const fields = startupPanelFields(saved, startupPanel(saved));
  assert.equal(fields.saved_stage_tab, 'browser');
  assert.equal(fields.saved_compact_chat, false);
  assert.equal(fields.overrode_saved, true);
  assert.equal(fields.stage_tab, 'board');
});

test('a host quit that is closing or saving never selects the browser stage', () => {
  assert.equal(closeNeedsBrowserSurface(null), false);
  assert.equal(closeNeedsBrowserSurface(undefined), false);
  assert.equal(closeNeedsBrowserSurface({ attempt: 'a1', phase: 'closing', retryable: false }), false);
  assert.equal(closeNeedsBrowserSurface({ attempt: 'a1', phase: 'saving', retryable: false }), false);
});

test('a blocked quit that waits for Retry closing still brings the browser surface forward', () => {
  assert.equal(closeNeedsBrowserSurface({ attempt: 'a1', phase: 'blocked', retryable: true }), true);
});

test('a page dialog held open by the quit brings the browser surface forward', () => {
  assert.equal(closeNeedsBrowserSurface({ attempt: 'a1', phase: 'closing', retryable: false }, 1), true);
  assert.equal(closeNeedsBrowserSurface(null, 1), false);
});
