import assert from 'node:assert/strict';
import test from 'node:test';
import { dispatchComposerSend } from '../src/shell/composerSendAdmission.ts';

test('a refused inbox send retains editor text and the conversation draft; an accepted send clears both', () => {
  let editor = 'latest message';
  let journalDraft = editor;
  const clearDraft = () => { editor = ''; journalDraft = ''; };
  const refused = dispatchComposerSend((text) => {
    assert.equal(text, 'latest message');
    // Mirrors useConversationInbox.send: the model-choice admission returns null before enqueue.
    return null;
  }, editor, false);
  if (refused) clearDraft();
  assert.equal(editor, 'latest message');
  assert.equal(journalDraft, 'latest message');

  const accepted = dispatchComposerSend((text) => {
    assert.equal(text, 'latest message');
    return 'accepted-inbox-item';
  }, editor, false);
  if (accepted) clearDraft();
  assert.equal(editor, '');
  assert.equal(journalDraft, '');
});
