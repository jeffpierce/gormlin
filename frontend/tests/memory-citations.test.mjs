import test from 'node:test';
import assert from 'node:assert/strict';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';
import { JSDOM } from 'jsdom';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
const { MemoryCitations } = await server.ssrLoadModule('/src/admin/MemoryCitations.tsx');
test.after(() => server.close());

const posting = (id, target = 'main', resolution = 'resolved') => ({
  source: { database: 'main', id }, target: { database: target, id: 10 }, resolution, resolved: resolution === 'resolved',
});
const reply = (q, fields = {}) => ({
  action: q.action, scope: q.databases, freshness: 'stamped',
  generations: q.databases.map((database) => ({ database, sequence: 2, digest: 'digest' })),
  ...(q.action === 'drift' ? { drift: [
    { database: 'main', missing_total: 0, extra_total: 0, missing: [], extra: [], quarantined: 'not-observed' },
  ] } : {}),
  ...(q.action === 'dangling' ? { out_of_scope: 0 } : {}),
  ...fields,
});

async function mount(t, respond) {
  const dom = new JSDOM('<!doctype html><div id="root"></div>');
  const globals = { window: dom.window, document: dom.window.document, IS_REACT_ACT_ENVIRONMENT: true };
  const saved = Object.fromEntries(Object.keys(globals).map((key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)]));
  for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, value });
  const container = document.getElementById('root');
  const root = createRoot(container);
  t.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [key, prior] of Object.entries(saved)) {
      if (prior) Object.defineProperty(globalThis, key, prior);
      else delete globalThis[key];
    }
  });

  const calls = [];
  const client = { async palaceCitations(query) { calls.push(query); return respond(query); } };
  const memory = { database: 'main', selectedID: 10, dirty: false, draft: { updated_at: 'saved' }, savedStatus: '', databases: [{ name: 'main' }, { name: 'other' }] };
  await act(async () => root.render(React.createElement(MemoryCitations, { client, memory, busy: false })));
  await act(async () => container.querySelector('button[aria-expanded]').click());
  const section = (action) => container.querySelector(`[aria-label="Citation ${action}"]`);
  const button = (action, label) => [...section(action).querySelectorAll('button')].find((candidate) => candidate.textContent.trim() === label);
  const click = async (action, label) => {
    const control = button(action, label);
    assert.ok(control?.getAttribute('aria-disabled') === 'false', `${action}: ${label} is operable`);
    await act(async () => control.click());
  };
  return { calls, container, section, button, click };
}

test('Admin follows each opaque cursor and shows only the current bounded page and its range', async (t) => {
  const first = posting(1);
  const second = posting(2);
  const { section, click, calls } = await mount(t, (q) => {
    const next = q.cursor ? {} : { next_cursor: `${q.action}-opaque` };
    if (q.action === 'drift') {
      return reply(q, { ...next, drift: [
        { database: 'main', missing_total: 1, extra_total: 1, missing: q.cursor ? [] : [first], extra: [], quarantined: '0' },
        { database: '', missing_total: 0, extra_total: 1, missing: [], extra: q.cursor ? [second] : [], quarantined: '0' },
      ] });
    }
    return reply(q, { ...next, visible_total: 2, [q.action]: q.cursor ? [second] : [first], ...(q.action === 'dangling' ? { out_of_scope: 5 } : {}) });
  });

  for (const action of ['backlinks', 'drift', 'dangling']) {
    assert.match(section(action).textContent, /Showing 1-1 of 2 /);
    assert.match(section(action).textContent, /main #1 cites main #10/);
    await click(action, 'Load next page');
    assert.equal(calls.at(-1).cursor, `${action}-opaque`);
    assert.deepEqual(calls.at(-1).databases, ['main']);
    assert.match(section(action).textContent, /Showing 2-2 of 2 /);
    assert.match(section(action).textContent, /main #2 cites main #10/);
    assert.doesNotMatch(section(action).textContent, /main #1 cites/);
    assert.equal(section(action).querySelector('button[aria-label^="Load next"]').getAttribute('aria-disabled'), 'true');
  }
  assert.match(section('drift').textContent, /Extra: main #2/);
  assert.match(section('dangling').textContent, /5 citations point to databases outside the read scope and were not checked/);
});

test('stale and invalid cursor failures keep an earlier page marked and restart without a cursor', async (t) => {
  const failures = {
    backlinks: { code: 'ERR-GENERATION-STALE', cause_detail: 'citation_cursor_stale', message: 'The projection changed.' },
    drift: { code: 'ERR-PROTOCOL-UNQUALIFIED', cause_detail: 'citation_cursor_invalid', message: 'This cursor is for another query.' },
  };
  let restarted = false;
  const { section, click, calls, button } = await mount(t, (q) => {
    if (q.cursor) throw failures[q.action];
    if (q.action === 'dangling') return reply(q, { out_of_scope: 3 });
    if (q.action === 'backlinks') return restarted ? reply(q) :
      reply(q, { next_cursor: 'backlinks-opaque', visible_total: 2, backlinks: [posting(1)] });
    return restarted ? reply(q) : reply(q, { next_cursor: 'drift-opaque', visible_total: 2, drift: [
      { database: 'main', missing_total: 2, extra_total: 0, missing: [posting(1)], extra: [], quarantined: '0' },
    ] });
  });
  assert.match(section('dangling').textContent, /Showing 0 of 0 dangling citations/);
  assert.match(section('dangling').textContent, /3 citations point to databases outside the read scope and were not checked/);
  for (const [action, failure] of Object.entries(failures)) {
    await click(action, 'Load next page');
    const alert = section(action).querySelector('[role="alert"]').textContent;
    assert.ok(alert.includes(`${failure.code} / ${failure.cause_detail}`));
    assert.ok(alert.includes(failure.message));
    assert.match(section(action).textContent, /Earlier result. Showing 1-1 of 2 /);
    assert.equal(button(action, 'Load next page').getAttribute('aria-disabled'), 'true');
    restarted = true;
    await click(action, 'Start over');
    restarted = false;
    assert.equal(calls.at(-1).cursor, undefined);
    assert.equal(section(action).querySelector('[role="alert"]'), null);
    assert.match(section(action).textContent, /Showing 0 of 0 /);
  }
});

test('a delayed old page cannot overwrite a changed scope', async (t) => {
  let complete;
  const { section, click, container } = await mount(t, (q) => {
    if (q.action !== 'backlinks' || q.databases.length > 1) return reply(q);
    if (q.cursor) return new Promise((resolve) => { complete = () => resolve(reply(q, { visible_total: 2, backlinks: [posting(2)] })); });
    return reply(q, { visible_total: 2, backlinks: [posting(1)], next_cursor: 'old' });
  });
  await click('backlinks', 'Load next page');
  await act(async () => [...container.querySelectorAll('fieldset label')].find((label) => label.textContent.trim() === 'other').querySelector('input').click());
  await act(async () => complete());
  assert.match(section('backlinks').textContent, /Scope: main, other/);
  assert.match(section('backlinks').textContent, /Showing 0 of 0 backlinks/);
  assert.doesNotMatch(section('backlinks').textContent, /main #2 cites/);
});
