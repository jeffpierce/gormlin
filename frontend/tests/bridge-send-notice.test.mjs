import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/bridgeSendNotice.tsx', import.meta.url)), formats: ['es'], fileName: 'bridge-send-notice' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { mergeNoticeHistory, noticeFromRow, typedErrorRow, toolCallStatus, renderFailure } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('classified send refusal stays visible through local notice refresh', () => {
  const row = { ...typedErrorRow('ERR-CONVERSATION-ACTION-CONFLICT', 'This command does not match its original request.', 'revision-conflict'),
    chronology: { groupId: 'local', createdAt: '2026-11-15T00:00:00Z', generation: 1, sequence: 1, source: 'retained' } };
  const item = { id: 'conversation', coordinate: { generation: 1 }, throughSequence: 1, notices: [row] };
  const first = mergeNoticeHistory(item, []);
  const second = mergeNoticeHistory({ ...item, notices: first }, [noticeFromRow(item, row)]);
  const failure = second[0].segments[0].toolCall;
  assert.equal(failure.causeType, 'revision-conflict');
  assert.equal(toolCallStatus(failure).kind, 'stale');
  const html = renderFailure(failure);
  assert.match(html, /Changed underneath/);
  assert.match(html, /does not match its original request/);
});
