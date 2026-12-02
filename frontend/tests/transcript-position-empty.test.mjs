import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { JSDOM } from 'jsdom';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const dom = new JSDOM('<div id="viewport"><div class="gormlinTranscript__window"><article data-transcript-row-id="message-1"></article></div></div>');
globalThis.CustomEvent = dom.window.CustomEvent;
const vite = await createIsolatedVite();
after(async () => { await vite.close(); dom.window.close(); });
const { saveTranscriptPosition, restoreTranscriptPosition, TRANSCRIPT_RESTORE_EVENT } = await vite.ssrLoadModule('/src/shell/transcriptPosition.ts');

test('an empty follow-mode mount preserves the saved anchor until rows return', () => {
  const viewport = dom.window.document.querySelector('#viewport');
  const window = viewport.querySelector('.gormlinTranscript__window');
  const row = window.querySelector('article');
  viewport.getBoundingClientRect = () => ({ top: 100 });
  row.getBoundingClientRect = () => ({ top: 80, bottom: 180 });
  saveTranscriptPosition('empty-follow-regression', viewport, false);
  row.remove();
  saveTranscriptPosition('empty-follow-regression', viewport, true);
  window.append(row);
  let restored;
  window.addEventListener(TRANSCRIPT_RESTORE_EVENT, (event) => {
    restored = { id: event.detail.id, offset: event.detail.offset };
    event.detail.restored = true;
  });
  let latest = false;
  assert.equal(restoreTranscriptPosition('empty-follow-regression', viewport, () => { latest = true; }), true);
  assert.deepEqual(restored, { id: 'message-1', offset: -20 });
  assert.equal(latest, false);
  saveTranscriptPosition('empty-follow-regression', viewport, true);
  assert.equal(restoreTranscriptPosition('empty-follow-regression', viewport, () => { latest = true; }), false);
  assert.equal(latest, true, 'a populated follow-mode mount still saves follow');
});
