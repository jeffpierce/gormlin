import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

// The panel's decisions are plain TypeScript so node --test can run them
// without React or a browser. The same transpile step the shell tests use.
const load = async (file) => {
  const source = await readFile(new URL(file, import.meta.url), 'utf8');
  const code = ts.transpileModule(source, {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
  }).outputText;
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);
};
const { orphanCheckOutcome, rowBelongsToAttachment, notAnOrphanHoldCauses } = await load('./orphanRowDecision.ts');
const held = (cause_detail) => ({ code: 'ERR-ORPHAN-HELD', cause_detail });

test('a correct not-an-orphan hold cause drops the row without a problem report', () => {
  for (const cause of ['dispatch_missing', 'dispatch_not_active_at_head']) {
    assert.equal(notAnOrphanHoldCauses.has(cause), true, cause);
    assert.deepEqual(orphanCheckOutcome(held(cause)), { decision: 'drop', cause }, cause);
  }
  assert.equal(orphanCheckOutcome(held('native_candidate_required')).decision, 'warn');
});

test('a coordination fault keeps the warning and names its cause', () => {
  for (const cause of ['attachment_target_mismatch', 'competing_dispatch', 'accepted_coordinate_invalid', 'native_attempt_missing']) {
    assert.deepEqual(orphanCheckOutcome(held(cause)), { decision: 'warn', cause }, cause);
  }
});

test('an unknown or absent hold cause warns instead of being guessed benign', () => {
  assert.deepEqual(orphanCheckOutcome(held('some_future_cause')), { decision: 'warn', cause: 'some_future_cause' });
  assert.deepEqual(orphanCheckOutcome(held(undefined)), { decision: 'warn', cause: undefined });
  assert.deepEqual(orphanCheckOutcome({ code: 'ERR-HOST-BUSY', cause_detail: 'dispatch_missing' }), { decision: 'warn', cause: undefined },
    'only ERR-ORPHAN-HELD publishes a hold cause');
  assert.deepEqual(orphanCheckOutcome(new Error('socket transport error')), { decision: 'warn', cause: undefined });
});

test('a retained row is checked only against the attachment that hydrated it', () => {
  assert.equal(rowBelongsToAttachment({ attachment_id: 'att-new' }, 'att-new'), true);
  assert.equal(rowBelongsToAttachment({ attachment_id: 'att-old' }, 'att-new'), false,
    'a reconnect swapped the attachment before its own hydration landed');
  assert.equal(rowBelongsToAttachment({}, 'att-new'), true, 'a row from an older page keeps the old behavior');
  assert.equal(rowBelongsToAttachment({ attachment_id: 'att-old' }, undefined), false);
});
