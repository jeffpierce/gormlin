import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Wire contract: the host declares a child result on InboxItem.child_result and
// on a tool-round control link's inbox_child_result as {kind, result_id} only
// (seam.InboxChildResult). The card decodes the item's own Content as the
// declared kind (seam.ChildResultInput, final_text_only.v1, both generated),
// names the child from its label read, and never decodes undeclared text.
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/childResultCardRender.tsx', import.meta.url)), formats: ['es'], fileName: 'child-result-card' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { entryRows, responseRows, workingResponseContent, appendInboxFrame, renderPending, renderRows, rememberChildResultLabel } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const delivered = (resultID, observation = {}, transcript = {}) => JSON.stringify({ schema_version: 'gormlin.work.child-result-input.v1', observation: {
  schema_version: 'gormlin.work.child-result.v1', result_id: resultID, outcome: 'completed', child: { conversation_id: 'child', standing_agent_id: 'agent:scout', head_id: 'h', generation: 0 },
  response: { blocks: [{ type: 'text', text: 'Pong.' }] }, ...observation,
  transcript: { delivery: 'final_text_only.v1', elided: true, transcript_blocks: 3, tool_calls: 1, final_text: 'present', ...transcript } } });
const declared = (resultID) => ({ kind: 'child_result.v1', result_id: resultID });
const item = (resultID = 'result-7', content = delivered(resultID)) => ({ item_id: `wake-${resultID}`, conversation_id: 'parent-conversation', origin: 'agent',
  source_ref: `child result ${resultID}`, child_result: declared(resultID), content: { blocks: [{ type: 'text', text: content }] },
  state: 'delivered', boundary: 'tool_round', revision: 2, arrival_sequence: 1, created_at: '2026-11-04T23:00:00Z' });
const entry = (inboxItem) => ({ message_id: 'parent-message', operation_id: 'parent-operation', created_at: inboxItem.created_at, inbox_items: [inboxItem], input: inboxItem.content, outcome: 'completed' });
const working = (inboxItem, link) => ({ revision: 1, turns: [{ sequence: 1, role: 'user', content: inboxItem.content, control_links: [{ inbox_item_id: inboxItem.item_id, inbox_origin: 'agent',
  inbox_source_ref: inboxItem.source_ref, inbox_delivery_state: 'delivered', inbox_block_start: 0, inbox_block_count: 1, ...link }] }] });
const withChronology = (rows) => rows.map((row) => ({ ...row, chronology: { groupId: 'g', createdAt: '2026-11-04T23:00:00Z', source: 'baseline', hostMessageId: 'parent-message' } }));
// Visible markup only: the context-menu copy attributes keep the message's exact content.
const visible = (markup) => markup.replace(/ data-context-menu-markdown="[^"]*"/g, '');

rememberChildResultLabel({ schema_version: 'gormlin.conversation.child-result-label.v1', result_id: 'result-7', title: 'Ping check', agent: 'Scout' });

// A delivered worker result is the agent's input: it starts as one line, "<title>: <first line of the reply>",
// and opens on request. The tool-call count and Open child conversation are inside the opened row only.
function assertCard(html, { name = 'Scout', title = 'Ping check' } = {}) {
  const markup = visible(html);
  assert.match(markup, new RegExp(`toolCallRow__name">${name}<`));
  assert.ok(markup.includes(`toolCallRow__summary">${title ? `${title}: ` : ''}Pong.<`));
  assert.match(markup, /aria-expanded="false"/);
  assert.doesNotMatch(markup, /1 tool call<|Open child conversation/);
  assert.doesNotMatch(markup, /transcript_blocks|schema_version/);
}

test('a declared child result is a card when stored, delivered at a tool round and live; waiting, it is not drawn in the chat', () => {
  const seven = item();
  assertCard(renderRows(entryRows([entry(seven)])));
  assertCard(renderRows(withChronology(responseRows(workingResponseContent(working(seven, { inbox_child_result: declared('result-7') }))))));
  const live = []; appendInboxFrame(live, seven);
  assertCard(renderRows(withChronology(live)));
  // A worker's result waiting for the agent is the agent's input, not part of the person's chat.
  assert.equal(renderPending({ ...seven, state: 'pending' }), '');
});

test('before its label is read, the card names the agent from the content', () => {
  assertCard(renderRows(entryRows([entry(item('result-8'))])), { name: 'agent:scout', title: '' });
});

test('a missing final text shows the host note, never the payload', () => {
  const note = 'The child reported no assistant content at all (outcome cancelled); see error/hold.';
  const markup = visible(renderRows(entryRows([entry(item('result-7', delivered('result-7', { outcome: 'cancelled', response: undefined }, { final_text: 'absent', final_text_note: note })))])));
  // The one line carries the host note; Open child conversation is inside the opened row only.
  assert.ok(markup.includes(`toolCallRow__summary">Ping check: ${note}<`));
  assert.doesNotMatch(markup, /transcript_blocks/);
});

test('an earlier dispatch refusal or hold preserves its reason without declaring the child failed', () => {
  const source = { kind: 'admission_decision', operation_id: 'earlier-op', receipt_id: 'earlier-receipt', decision_command_id: 'earlier-command' };
  const cases = [
    { outcome: 'failed', error: { message: 'The selected route is unavailable.' }, label: 'Earlier dispatch refused', reason: 'The selected route is unavailable.' },
    { outcome: 'held', hold: { reason: 'Choose a model before sending.' }, label: 'Earlier dispatch held', reason: 'Choose a model before sending.' },
  ];
  for (const { label, reason, ...decision } of cases) {
    const content = delivered('result-7', { ...decision, source, decision_id: 'decision', response: undefined },
      { final_text: 'absent', final_text_note: 'The child reported no assistant content at all (outcome failed); see error/hold.' });
    const markup = visible(renderRows(entryRows([entry(item('result-7', content))])));
    assert.match(markup, new RegExp(`toolCallRow__stateWord"[^>]*>${label}<`));
    assert.ok(markup.includes(`toolCallRow__summary">Ping check: ${reason}<`));
    assert.match(markup, new RegExp(`aria-label="Child result from Scout, Ping check, ${label}:`));
    // "This records one dispatch decision" and the Dispatch outcome detail are inside the opened row only.
    assert.doesNotMatch(markup, /child reported no assistant content|child returned no final text|1 tool call</);
  }
});

test('a dispatch decision with incomplete source identity remains visibly undecodable', () => {
  const content = delivered('result-7', { outcome: 'failed', source: { kind: 'admission_decision' }, response: undefined }, { final_text: 'absent' });
  const markup = visible(renderRows(entryRows([entry(item('result-7', content))])));
  assert.match(markup, /dispatch decision identity is incomplete/);
  assert.match(markup, /Raw text/);
});

// seam.ChildResultDelivery.QuietTurns: the fan-in wake's fold of quiet turns rides the same delivered payload.
test('a fan-in wake shows the quiet turns the host folded into it', () => {
  const note = 'The child went idle with all of its subagents and jobs finished, and its last turn had no final text.';
  const fold = { count: 2, last_result_id: 'quiet-2', note: '2 earlier turn(s) of this child ended with no text.' };
  const markup = visible(renderRows(entryRows([entry(item('result-7', delivered('result-7', { response: undefined, quiet_turns: fold }, { final_text: 'absent', final_text_note: note })))])));
  assert.ok(markup.includes(`toolCallRow__summary">Ping check: ${note}<`));
  // The quiet-turn count ("2 earlier turns", "Quiet turns folded") is inside the opened row only.
  assert.doesNotMatch(visible(renderRows(entryRows([entry(item())]))), /earlier turn|Quiet turns folded/);
});

test('child-result JSON without a declaration stays verbatim text; nothing is sniffed', () => {
  const { child_result: _, ...undeclared } = item();
  const markup = visible(renderRows(entryRows([entry(undeclared)])));
  assert.match(markup, /transcript_blocks/);
  assert.doesNotMatch(markup, /Open child conversation|1 tool call</);
});

test('declared content that does not decode names its cause, keeps the raw text collapsed and still opens the child', () => {
  const cases = [
    [delivered('result-7', { outcome: 'exploded' }), /unknown outcome &quot;exploded&quot;/],
    [delivered('result-9'), /its content belongs to result &quot;result-9&quot;/],
    [JSON.stringify({ schema_version: 'gormlin.work.child-result-input.v1', observation: { result_id: 'result-7', outcome: 'completed' } }), /delivered as the full transcript/],
    ['not json', /its content is not the delivered JSON/],
  ];
  for (const [content, cause] of cases) {
    const markup = visible(renderRows(entryRows([entry(item('result-7', content))])));
    assert.match(markup, /Child result could not be shown: /);
    assert.match(markup, cause);
    assert.match(markup, /<details><summary[^>]*>Raw text<\/summary><pre[^>]*>/);
    assert.match(markup, /Open child conversation/);
  }
});
