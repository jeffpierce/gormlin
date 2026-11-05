import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Wire contract: the host declares a child result on InboxItem.child_result and
// on a tool-round control link's inbox_child_result (seam.InboxChildResult,
// generated into common.gen.ts). The transcript draws the card from that
// declaration on every path, and never from the item's text.
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/childResultCardRender.tsx', import.meta.url)), formats: ['es'], fileName: 'child-result-card' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { entryRows, responseRows, workingResponseContent, appendInboxFrame, renderPending, renderRows } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const raw = JSON.stringify({ schema_version: 'gormlin.work.child-result-input.v1', observation: { schema_version: 'gormlin.work.child-result.v1', result_id: 'result-7',
  outcome: 'completed', response: { blocks: [{ type: 'text', text: 'Pong.' }] }, transcript: { delivery: 'final_text_only.v1', transcript_blocks: 3, tool_calls: 1, final_text: 'present' } } });
const declaration = { kind: 'child_result.v1', result_id: 'result-7', title: 'Ping check', agent: 'Scout', outcome: 'completed', final_text: 'Pong.', tool_calls: 1 };
const item = { item_id: 'wake-7', conversation_id: 'parent-conversation', origin: 'agent', source_ref: 'child result result-7', child_result: declaration,
  content: { blocks: [{ type: 'text', text: raw }] }, state: 'delivered', boundary: 'tool_round', revision: 2, arrival_sequence: 1, created_at: '2026-11-04T23:00:00Z' };
const entry = (inboxItem) => ({ message_id: 'parent-message', operation_id: 'parent-operation', created_at: inboxItem.created_at, inbox_items: [inboxItem], input: inboxItem.content, outcome: 'completed' });
const working = (link) => ({ revision: 1, turns: [{ sequence: 1, role: 'user', content: item.content, control_links: [{ inbox_item_id: item.item_id, inbox_origin: 'agent',
  inbox_source_ref: item.source_ref, inbox_delivery_state: 'delivered', inbox_block_start: 0, inbox_block_count: 1, ...link }] }] });
const withChronology = (rows) => rows.map((row) => ({ ...row, chronology: { groupId: 'g', createdAt: item.created_at, source: 'baseline', hostMessageId: 'parent-message' } }));

// Visible markup only: the context-menu copy attributes keep the message's exact content.
const visible = (markup) => markup.replace(/ data-context-menu-markdown="[^"]*"/g, '');
function assertCard(html, { open = true } = {}) {
  const markup = visible(html);
  assert.match(markup, /Scout/);
  assert.match(markup, /Ping check/);
  assert.match(markup, /Pong\./);
  assert.match(markup, /1 tool call</);
  assert.equal(markup.includes('Open child conversation'), open);
  assert.doesNotMatch(markup, /transcript_blocks|schema_version/);
}

test('a declared child result is a card when stored, delivered at a tool round, live and pending', () => {
  assertCard(renderRows(entryRows([entry(item)])));
  assertCard(renderRows(withChronology(responseRows(workingResponseContent(working({ inbox_child_result: declaration }))))));
  const live = []; appendInboxFrame(live, item);
  assertCard(renderRows(withChronology(live)));
  assertCard(renderPending({ ...item, state: 'pending' }), { open: false });
});

test('a missing final text shows the host note, never the payload', () => {
  const note = 'The child reported no assistant content at all (outcome cancelled); see error/hold.';
  const markup = visible(renderRows(entryRows([entry({ ...item, child_result: { ...declaration, outcome: 'cancelled', final_text: undefined, final_text_note: note } })])));
  assert.match(markup, /reported no assistant content at all/);
  assert.match(markup, /Open child conversation/);
  assert.doesNotMatch(markup, /transcript_blocks/);
});

test('child-result JSON without a declaration stays verbatim text; nothing is sniffed', () => {
  const { child_result: _, ...undeclared } = item;
  const markup = renderRows(entryRows([entry(undeclared)]));
  assert.match(markup, /transcript_blocks/);
  assert.doesNotMatch(markup, /Open child conversation|1 tool call</);
});

test('a declaration that does not decode names its cause and keeps the raw text collapsed', () => {
  const markup = renderRows(entryRows([entry({ ...item, child_result: { ...declaration, outcome: 'exploded' } })]));
  assert.match(markup, /Child result could not be shown: unknown outcome &quot;exploded&quot;/);
  assert.match(markup, /<details><summary[^>]*>Raw text<\/summary><pre[^>]*>[^<]*transcript_blocks/);
  assert.doesNotMatch(markup, /Open child conversation/);
});
