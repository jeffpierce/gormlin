import assert from 'node:assert/strict';
import test from 'node:test';
import { transcriptRevision } from '../src/shell/transcriptRevision.ts';

test('transcript revision is cached by snapshot identity and changes for content snapshots', () => {
  const original = [{ id: 'assistant-1', segments: [
    { kind: 'text', id: 'text-1', text: 'same-size text' },
    { kind: 'tool-call', id: 'tool-1', toolCall: { kind: 'live-tool-call', status: 'running', result: '' } },
    { kind: 'image', id: 'image-1', block: { uri: 'image:one' } },
    { kind: 'inbox', id: 'inbox-1', itemIDs: ['item-1'], text: 'queued' },
  ] }];
  const revision = transcriptRevision(original);
  assert.equal(transcriptRevision(original), revision);

  const changes = [
    (message) => ({ ...message, segments: [{ ...message.segments[0], text: 'same-size TEXT' }, ...message.segments.slice(1)] }),
    (message) => ({ ...message, segments: [...message.segments.slice(0, 1), { ...message.segments[1], toolCall: { ...message.segments[1].toolCall, status: 'done', result: 'same' } }, ...message.segments.slice(2)] }),
    (message) => ({ ...message, segments: [...message.segments.slice(0, 2), { ...message.segments[2], block: { uri: 'image:two' } }, ...message.segments.slice(3)] }),
    (message) => ({ ...message, segments: [...message.segments.slice(0, 3), { ...message.segments[3], text: 'delivered' }] }),
  ];
  for (const change of changes) assert.notEqual(transcriptRevision([change(original[0])]), revision);
});
