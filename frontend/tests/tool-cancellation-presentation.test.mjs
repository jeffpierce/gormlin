import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/toolCancellationRender.tsx', import.meta.url)), formats: ['es'], fileName: 'tool-cancellation' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { projectToolResult } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
// Same raw body and provider tool identity as the actual Source89 stopped exec;
// only the new host-qualified fact is added. No text or parent-outcome inference.
const toolID = 'toolu_01KAmsG8ui1ztoNPFPh8LPJA';
const fact = { source: 'internal/tools.Registry', tool_call_id: toolID, outcome: 'cancelled', code: 'ERR-TOOL-CANCELLED' };
const canonical = { tool_call_id: toolID, is_error: true, content: { blocks: [{ type: 'text', text: 'context canceled' }] },
  metadata: { gormlin_tool_termination: fact } };

test('typed host cancellation survives actual live and cold projections in one existing compact row; unqualified failures remain failures', () => {
  for (const cold of [false, true]) {
    const original = structuredClone(canonical);
    const shown = projectToolResult(canonical, cold);
    assert.deepEqual(shown.call.resultMetadata, canonical.metadata);
    assert.equal(shown.call.errorMessage, 'context canceled');
    assert.deepEqual(shown.call.blocks, [{ kind: 'text', text: 'context canceled', rawData: undefined }]);
    assert.equal(shown.state.kind, 'cancelled');
    assert.deepEqual(shown.presentation, { summary: 'Ran command', stillRunning: false, stateWord: 'Stopped', observedStatus: 'error' });
    assert.match(shown.html, /data-state="cancelled"/);
    assert.match(shown.html, /aria-label="exec: Ran command · cancelled, Stopped("|, started )/);
    assert.equal((shown.html.match(/>Stopped<\/span>/g) ?? []).length, 1);
    assert.doesNotMatch(shown.html.replace(/ data-context-menu-[a-z-]+="[^"]*"/g, ''), /failed|context canceled|process|rollback/);
    assert.deepEqual(canonical, original);
    for (const failure of [
      { ...canonical, metadata: undefined },
      { ...canonical, metadata: { gormlin_tool_termination: { ...fact, source: 'remote tool' } } },
      { ...canonical, metadata: { gormlin_tool_termination: { ...fact, tool_call_id: 'different-call' } } },
      { ...canonical, metadata: { gormlin_tool_termination: { ...fact, code: 'ERR-TOOL-TIMEOUT' } } },
      { ...canonical, metadata: undefined, content: { blocks: [{ type: 'text', text: 'exit status 7' }] } },
    ]) {
      const failed = projectToolResult(failure, cold);
      assert.equal(failed.state.kind, 'failed'); assert.equal(failed.presentation.stateWord, undefined);
      assert.match(failed.presentation.summary, /failed:/); assert.doesNotMatch(failed.html, />Stopped</);
    }
    const success = projectToolResult({ ...canonical, is_error: false }, cold);
    assert.equal(success.state.kind, 'completed'); assert.equal(success.presentation.stateWord, undefined);
  }
});
