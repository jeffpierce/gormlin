import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { build } from 'vite';

async function loadEntry(relative) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(relative, import.meta.url)), formats: ['es'], fileName: 'agent-election' } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { AgentDefinitionSubmit } = await loadEntry('../src/admin/AgentDefinitionSubmit.tsx');
const { confirmElection, electionFor } = await loadEntry('../src/admin/agentDefOperation.ts');
const cleanLoaded = { historical: false, busy: false, saving: false, sourceLoaded: true, dirty: false, pending: false };
const memory = { id: 42, created_at: '2026-10-18T08:00:00Z', updated_at: '2026-10-18T09:00:00Z',
  memory_type: 'agent_def', subject: 'agent:prime:main',
  content: 'name: "Prime"\nenabled: true\nstanding: true\ninstructions: ""\neffort: low\n',
  keywords: [], tags: [], foundational: false, archived: false };

test('a loaded optional-field-only Palace version exposes the existing election action', () => {
  const html = renderToStaticMarkup(createElement(AgentDefinitionSubmit, cleanLoaded));
  assert.match(html, /type="submit"/);
  assert.match(html, />Elect this version<\/button>/);
  assert.doesNotMatch(html, /disabled/);
  assert.match(renderToStaticMarkup(createElement(AgentDefinitionSubmit, { ...cleanLoaded, busy: true })), /disabled/);
  assert.match(renderToStaticMarkup(createElement(AgentDefinitionSubmit, { ...cleanLoaded, saving: true })), /disabled/);
  assert.equal(renderToStaticMarkup(createElement(AgentDefinitionSubmit, { ...cleanLoaded, historical: true })), '');
});

test('clean source election retains the exact loaded source coordinate and definition revision', async () => {
  const commands = [];
  const pending = electionFor(memory, 7, 15);
  const elected = { standing_agent_id: memory.subject, revision: 8,
    source: { reference: { database: 'agents', memory_id: memory.id, digest: 'a'.repeat(64) } } };
  const result = await confirmElection({
    applyConfig: async (command) => { commands.push(command); return { command_id: command.command_id, outcome: 'applied', consumer_errors: [] }; },
    readConfig: async () => ({ revision: 16, standing_agents: [elected] }),
  }, pending, () => assert.fail('an uncontended election must not mint a replacement command'));
  assert.equal(commands.length, 1);
  assert.deepEqual(commands[0], { command_id: pending.commandId, expected_revision: 15, patch: { standing_agent: {
    standing_agent_id: memory.subject, expected_definition_revision: 7,
    election: { database: 'agents', memory_id: 42, expected_updated_at: memory.updated_at },
  } } });
  assert.equal(result.elected, elected);
  assert.equal(result.superseded, false);
});

test('the enabled action preserves a host source-version rejection instead of claiming election', async () => {
  const pending = electionFor(memory, 7, 15);
  let commands = 0;
  await assert.rejects(confirmElection({
    applyConfig: async (command) => { commands++; return { command_id: command.command_id, outcome: 'rejected',
      error_code: 'ERR-GENERATION-STALE', message: 'The loaded Palace source changed.' }; },
    readConfig: async () => assert.fail('a rejected source is not an active election'),
  }, pending, () => assert.fail('do not silently elect a replacement source')), /ERR-GENERATION-STALE/);
  assert.equal(commands, 1);
});
