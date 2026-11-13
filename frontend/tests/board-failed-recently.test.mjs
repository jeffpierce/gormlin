import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { jobRow, failedRecentlyCount } = await load('../src/control-plane/boardWork.ts', 'boardwork');

const job = (outcome, toolCallId) => ({ job_id: `j-${outcome}-${toolCallId}`, job_attempt_id: 'a1', state: 'terminal', outcome,
  created_at: '2026-11-04T21:00:00Z', updated_at: '2026-11-04T21:00:05Z', command: { command: 'go', args: ['test'] },
  producer: { kind: 'work', principal_id: 'p', host_id: 'h', conversation_id: 'c', standing_agent_id: 'agent:prime:main', operation_id: 'o', tool_call_id: toolCallId } });

// The project lead 2026-11-04 13:15: "We're putting up failures for commands that get redone, it's not a good look."
test('an agent tool-step command that failed is not counted in Failed recently, but its row still says failed', { timeout: 30000 }, () => {
  const agentFail = jobRow(job('failed', 'toolu_1'));
  assert.equal(agentFail.agentStep, true);
  assert.equal(failedRecentlyCount([agentFail, jobRow(job('succeeded', 'toolu_2'))]), 0);
  const operatorFail = jobRow(job('failed', ''));
  assert.equal(operatorFail.agentStep, false);
  assert.equal(failedRecentlyCount([agentFail, operatorFail]), 1);
  assert.equal(agentFail.state, operatorFail.state, 'the row keeps the real outcome');
});
