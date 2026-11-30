import assert from 'node:assert/strict';
import test from 'node:test';
import { statSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

// The page's modules are TypeScript with extensionless relative imports. This
// loads them the way the page does, so the test drives the real code.
const loaded = new Map();
function fileOf(specifier, base) {
  const url = new URL(specifier, base);
  for (const candidate of [url, new URL(`${url.href}.ts`, base), new URL(`${url.href}/index.ts`, base)]) {
    try { if (statSync(candidate).isFile()) return candidate; } catch { /* try the next shape */ }
  }
  throw new Error(`no module for ${specifier}`);
}
async function moduleURL(specifier, base) {
  const path = fileOf(specifier, base);
  if (loaded.has(path.href)) return loaded.get(path.href);
  const source = await readFile(path, 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [, spec] of code.matchAll(/from ['"](\.[^'"]+)['"]/g)) {
    const child = await moduleURL(spec, path);
    code = code.replaceAll(`'${spec}'`, `'${child}'`).replaceAll(`"${spec}"`, `"${child}"`);
  }
  const data = `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
  loaded.set(path.href, data);
  return data;
}
const { createReturnLedger, removeInboxItem } = await import(await moduleURL('./inboxRemove.ts', import.meta.url));
const { returnUndeliveredMessage } = await import(await moduleURL('./pendingInboxReturn.ts', import.meta.url));

// The host's answer when the queued message is gone: it is not queued any more.
// cause_type is the host's closed classification; the page never reads the message text.
const NOT_QUEUED = { code: 'ERR-PROTOCOL-UNQUALIFIED', message: 'This message is no longer queued.', cause_type: 'target-not-found' };
// The host's answer when the message was already handed to the model: still a refusal to take it back.
const HANDED_OVER = { code: 'ERR-CONVERSATION-ACTION-CONFLICT', message: 'This message was already handed to the model, so it cannot be taken back. It stays as sent.', cause_type: 'revision-conflict' };
const ITEM = { item_id: '5906c34e-25f6-489e-9036-d1dbacded957', conversation_id: '9a3aa7d8407889bfe2721796a2712379',
  content: { blocks: [{ type: 'text', text: 'the person own words' }] }, origin: 'operator', state: 'failed', revision: 2, arrival_sequence: 297, created_at: '2026-11-29T13:05:47Z' };
const CHIP = { item: ITEM, held: false };

test('a host that no longer has the message queued has done what the person asked', async () => {
  const client = { conversationInboxRemove: async () => { throw NOT_QUEUED; } };
  assert.equal(await removeInboxItem(client, ITEM), 'already-gone');
});

test('a message the host already handed to the model is still the host plain reply', async () => {
  const client = { conversationInboxRemove: async () => { throw HANDED_OVER; } };
  await assert.rejects(() => removeInboxItem(client, ITEM), (error) => error === HANDED_OVER);
});

test('one undelivered message is taken back once, not once per surface that draws it', async () => {
  const ledger = createReturnLedger();
  let takeBacks = 0;
  const takeBack = async () => { takeBacks += 1; return 'already-gone'; };
  // The chat surface and a board pane draw the same queue.
  await returnUndeliveredMessage(ledger, CHIP, takeBack);
  await returnUndeliveredMessage(ledger, CHIP, takeBack);
  assert.equal(takeBacks, 1);
  assert.equal(ledger.state(ITEM.item_id), 'returned');
});

test('the person own button must not put the same text into the composer twice', () => {
  const ledger = createReturnLedger();
  assert.equal(ledger.claim(ITEM.item_id, true), true);
  ledger.markReturned(ITEM.item_id);
  assert.equal(ledger.claim(ITEM.item_id, false), false);
});

test('a take-back that failed may be tried again by the person', () => {
  const ledger = createReturnLedger();
  assert.equal(ledger.claim(ITEM.item_id, true), true);
  assert.equal(ledger.claim(ITEM.item_id, false), true);
});
