import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build, normalizePath } from 'vite';

// Drives the real browser control hook over a stand-in host channel. The host numbers every state and reply
// (secure_text_seq). Once the shell has applied a newer one, the host may have let the window back into screen
// capture, so an older one must not put a Secure page's text back, whatever its observation revision says.
const harness = normalizePath(fileURLToPath(new URL('./fixtures/hookHarness.ts', import.meta.url)));
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  plugins: [{ name: 'hook-harness', enforce: 'pre',
    resolveId: (id, importer) => id === 'react' && importer?.includes('/src/browser/') ? harness : null }],
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/browserLateState.ts', import.meta.url)), formats: ['es'], fileName: 'browser-late-state' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const code = 'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64');

globalThis.document ??= { querySelector: () => null };
globalThis.requestAnimationFrame ??= (callback) => setTimeout(callback, 0);
globalThis.cancelAnimationFrame ??= (id) => clearTimeout(id);
console.info = () => undefined;
const timer = globalThis.setTimeout; // an unanswered request's 10 s deadline must not hold the test process open
globalThis.setTimeout = (callback, ms, ...rest) => { const id = timer(callback, ms, ...rest); if (ms >= 10_000) id.unref(); return id; };

let mounts = 0;
/** One page over one host: a fresh module per page, since the page client is shared. */
async function page() {
  const listeners = [], asked = [];
  globalThis.window = Object.assign(new EventTarget(), { gormlinHost: {
    postMessage: (text) => { const message = JSON.parse(text).payload; if (message.schema_version === 'gormlin.browser.control.v1') asked.push(message); },
    addEventListener: (type, listener) => { if (type === 'message') listeners.push(listener); },
  } });
  const { renderHook, useBrowserControl } = await import(`${code}#${mounts += 1}`);
  const hook = await renderHook(() => useBrowserControl());
  const send = async ({ kind, ...payload }) => { for (const listener of listeners) listener({ data: { kind, payload } }); await hook.settle(); };
  return {
    get state() { return hook.current.state; },
    post: (payload) => send({ kind: 'event', schema_version: 'gormlin.browser.state.v1', correlation_id: `state-${Math.random()}`, payload }),
    // The state request the page sent when it opened is still unanswered, so its reply can arrive at any time.
    async reply(payload) {
      const request = asked.find((message) => message.payload.action === 'state');
      assert.ok(request, 'the page asked the host for its state');
      await send({ kind: 'reply', schema_version: 'gormlin.browser.control.v1', correlation_id: request.correlation_id,
        payload: { ...payload, action: 'state', outcome: 'observed' } });
    },
  };
}

const owner = (revision, state) => ({ revision, state, auto_acquire: true, owner: null, previous_owner: null, resumable: false,
  expires_at: null, cause: '', effect_unobserved: false, latch_durability: 'saved', latch_durability_revision: revision });
const observed = (revision, url, title) => ({ revision, document_revision: 1, native_browser_id: 1, request_status: 0, url, title,
  title_observed: true, loading: false, observed_at: '2026-12-21T00:00:00Z' });
const historyStatus = { revision: 3, loading: false, read_error: '', write_error: '', truncated: false, last_loaded_at: null, receipt_id: 'h' };
function state(seq, revision, extra = {}) {
  return { secure_text_seq: seq, close_revision: 1, input_owner: owner(1, 'human'), attached: true, target_id: 'target', generation: 1,
    url: 'https://news.example/', title: 'News', loading: false, can_go_back: false, can_go_forward: false,
    observation: observed(revision, 'https://news.example/', 'News'), navigation: null, keyboard_shortcut: null, source_progress: null,
    tabs: [{ id: 'news', url: 'https://news.example/', title: 'News', loading: false, pinned: false }], active_tab_id: 'news',
    history_status: historyStatus, history: [], bookmarks: [], answers: [], external_open_seq: 0, downloads: [], find: null,
    page_permissions: [], popups: [], js_dialogs: [], page_permission_rules: [], ...extra };
}
const SITE = 'https://bank.example/claims';
/** The state from while the Secure tab was on stage, with its text everywhere a state can carry it. */
const secureState = (seq, revision) => state(seq, revision, {
  url: SITE, title: 'Claim bank.example', observation: observed(revision, SITE, 'Claim bank.example'), active_tab_id: 'bank',
  tabs: [{ id: 'bank', url: SITE, title: 'Claim bank.example', loading: false, pinned: false, secure: true, favicon_url: 'bank.example.png' }],
  popups: [{ id: 9, opener_tab_id: 'bank', url: 'https://bank.example/letter', title: 'Letter bank.example' }],
  error: `load failed: timed out for ${SITE}`, find: { query: 'bank.example', count: 1, active: 1, done: true },
  navigation: { operation_id: 'n', action: 'navigate', outcome: 'issued', requested_url: SITE, observed_state: observed(revision, SITE, 'Claim') },
  secure: { reach: 'sites', reach_label: 'Sites', cookies: 'sealed', notice: { id: 'x', code: 'site', message: 'Blocked in secure tab: bank.example' } },
  source_progress: { operation_id: 'o', target_id: 'target', generation: 1, sources_read: 1, latest_host: 'bank.example', observed_at: '' },
  js_dialogs: [{ id: '1', tab_id: 'bank', kind: 'alert', origin: 'https://bank.example', message: 'Code', default_text: '', truncated: false, popup: false, reload: false, secure: true }],
  page_permissions: [{ id: '5', tab_id: 'bank', origin: 'https://bank.example', permissions: ['camera'], scope: 'secure_session', secure: true }],
});

for (const [name, revision] of [['a lower', 4], ['an equal', 5], ['a higher', 6]]) {
  for (const route of ['post', 'reply']) {
    test(`a late ${route === 'post' ? 'posted state' : 'state reply'} with ${name} observation revision brings no Secure page text back`, async () => {
      const browser = await page();
      await browser.post(state(8, 5));
      const before = JSON.parse(JSON.stringify(browser.state));
      assert.equal(before.title, 'News', 'the newer state is applied');
      await browser[route](secureState(7, revision));
      assert.doesNotMatch(JSON.stringify(browser.state), /bank\.example/);
      assert.deepEqual(JSON.parse(JSON.stringify(browser.state)), before, 'the newer state stays as it was');
    });
  }
}

for (const route of ['post', 'reply']) {
  test(`a late ${route === 'post' ? 'posted state' : 'state reply'} still delivers a newer input owner, close status, history status and keyboard receipt`, async () => {
    const browser = await page();
    await browser.post(state(8, 5));
    const shortcut = { receipt_id: 'k1', key: 'F', action: 'open_find', target_id: 'target', generation: 1, outcome: 'forwarded' };
    const entry = { id: 'e', url: 'https://news.example/', title: 'News', observed_at: '' };
    await browser[route]({ ...secureState(7, 5), input_owner: owner(2, 'agent'), close: { attempt: 'c', phase: 'saving', retryable: false }, close_revision: 2,
      history_status: { ...historyStatus, revision: 4 }, history: [entry], keyboard_shortcut: shortcut });
    assert.equal(browser.state.input_owner.state, 'agent');
    assert.equal(browser.state.close?.phase, 'saving');
    assert.equal(browser.state.close_revision, 2);
    assert.deepEqual(browser.state.history, [entry]);
    assert.equal(browser.state.keyboard_shortcut?.receipt_id, 'k1');
    assert.doesNotMatch(JSON.stringify(browser.state), /bank\.example/);
  });
}

test('states in order are applied as they come, Secure or not', async () => {
  const browser = await page();
  await browser.post(state(1, 1));
  assert.equal(browser.state.title, 'News');
  await browser.reply(state(2, 1, { title: 'Weather' }));
  assert.equal(browser.state.title, 'Weather', 'an equal observation revision is applied');
  await browser.post(secureState(3, 2));
  assert.equal(browser.state.url, SITE, 'the current state shows its Secure page');
  await browser.post(state(4, 3));
  assert.doesNotMatch(JSON.stringify(browser.state), /bank\.example/);
});

test('states without a number, from an older host, are ordered by observation as before', async () => {
  const browser = await page();
  await browser.post(state(undefined, 5));
  await browser.post(state(undefined, 5, { title: 'Same' }));
  assert.equal(browser.state.title, 'Same');
  await browser.post(state(undefined, 4, { title: 'Older' }));
  assert.equal(browser.state.title, 'Same');
});
