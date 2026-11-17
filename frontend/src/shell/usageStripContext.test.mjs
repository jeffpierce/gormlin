import assert from 'node:assert/strict';
import test from 'node:test';
// Node strips the module's types itself; it has no runtime imports.
import { contextFigureKey, contextFigureToShow } from './usageStripContext.ts';

const model = { pool_id: '', account_id: 'acct', vendor_model_id: 'model-a' };

test('a reading is shown and remembered; a turn with no reading keeps the last figure', () => {
  const memory = new Map();
  const key = contextFigureKey('conv-1', model);
  assert.deepEqual(contextFigureToShow(memory, key, { tokens: '12.3k', percent: 6.1 }), { tokens: '12.3k', percent: 6.1 });
  assert.deepEqual(contextFigureToShow(memory, key, undefined), { tokens: '12.3k', percent: 6.1 });
  assert.deepEqual(contextFigureToShow(memory, key, { tokens: undefined, percent: undefined }), { tokens: '12.3k', percent: 6.1 });
});

test('nothing is shown before the first reading, and another model or chat does not borrow it', () => {
  const memory = new Map();
  const key = contextFigureKey('conv-1', model);
  assert.equal(contextFigureToShow(memory, key, undefined), undefined);
  contextFigureToShow(memory, key, { tokens: 0 });
  assert.equal(contextFigureToShow(memory, contextFigureKey('conv-1', { ...model, vendor_model_id: 'model-b' }), undefined), undefined);
  assert.equal(contextFigureToShow(memory, contextFigureKey('conv-2', model), undefined), undefined);
});

test('a zero count is a figure; no chat has no key', () => {
  const memory = new Map();
  assert.deepEqual(contextFigureToShow(memory, contextFigureKey('conv-1', model), { tokens: 0 }), { tokens: 0 });
  assert.equal(contextFigureKey(undefined, model), undefined);
  assert.equal(contextFigureToShow(memory, undefined, undefined), undefined);
});
