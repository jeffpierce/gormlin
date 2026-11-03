import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const call = (name, args, extra) => toolResultPresentation({ kind: 'live-tool-call', toolCallId: 't', name, arguments: args, ...extra }).summary;

test('goal actions carry verbs and failures read Could not', () => {
  assert.match(call('jobs', { action: 'goal_create' }, { status: 'running' }), /^Created a goal/);
  assert.match(call('jobs', { action: 'goal_create' }, { status: 'error', result: 'ERR-GOAL-ACTIVE-EXISTS: already' }), /^Could not create a goal · failed: /);
});

test('a failed folded call does not wear its success verb', () => {
  const failed = call('agents', { action: 'retire', standing_agent_id: 'p' }, { status: 'error', result: 'Prime cannot be retired.' });
  assert.match(failed, /^Could not retire a standing agent · failed: /);
});
