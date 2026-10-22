import assert from 'node:assert/strict';
import test from 'node:test';
import { IMAGE_GENERATION_OFF_NOTICE, imageOutputNotice } from './imageOutputNotice.ts';

const view = (imageGeneration) => ({ accounts: [{ account_id: 'work', vendor_id: 'openai', label: 'Work', purpose: '', enabled: true,
  ...(imageGeneration ? { image_generation: true } : {}) }] });
const hosted = { image_output: 'account_opt_in' };

test('an image-capable OpenAI model on an account that has not opted in shows Gormlin\'s own notice', () => {
  assert.equal(imageOutputNotice(view(false), 'work', hosted), IMAGE_GENERATION_OFF_NOTICE);
  assert.equal(IMAGE_GENERATION_OFF_NOTICE, 'Image generation is off for this account — enable it in Admin → Providers.');
});

test('no notice once the account opts in, or for a model the route cannot give images', () => {
  assert.equal(imageOutputNotice(view(true), 'work', hosted), undefined);
  assert.equal(imageOutputNotice(view(false), 'work', undefined), undefined);
  assert.equal(imageOutputNotice(view(false), 'work', { effort: {} }), undefined);
  assert.equal(imageOutputNotice(view(false), 'other', hosted), undefined);
});
