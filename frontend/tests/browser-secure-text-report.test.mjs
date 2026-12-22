import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// The host keeps the window out of screen capture until the shell reports,
// by the state's number, that it painted a state with no secure page's
// dialog text on screen. The report comes from the document, two frames on.
async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { secureTextReporter, withoutStaleSecureText } = await load('../src/browser/browserSecureText.ts', 'browsersecuretext');

function frames() {
  let queue = [], next = 1;
  return {
    frame: (cb) => { const id = next++; queue.push({ id, cb }); return id; },
    cancel: (id) => { queue = queue.filter((f) => f.id !== id); },
    run() { const now = queue; queue = []; for (const f of now) f.cb(); },
    get pending() { return queue.length; },
  };
}

const secureDialog = { id: '1', tab_id: 'tab-1', kind: 'alert', origin: 'https://bank.example', message: 'Your code is 4921', default_text: '', truncated: false, popup: false, reload: false, secure: true };
const view = (seq, dialogs) => ({ secure_text_seq: seq, js_dialogs: dialogs });

test('nothing is reported while the secure text is still on screen', () => {
  const f = frames(); const sent = []; let onScreen = true;
  const r = secureTextReporter((seq) => sent.push(seq), () => onScreen, f.frame, f.cancel);
  r.accept(view(3, [secureDialog]));
  f.run(); f.run();
  assert.deepEqual(sent, [], 'text on screen: the window must stay out of capture');
  onScreen = false;
  r.accept(view(4, []));
  f.run();
  assert.deepEqual(sent, [], 'one frame is not proof of a paint');
  f.run();
  assert.deepEqual(sent, [4]);
  r.accept(view(4, []));
  f.run(); f.run();
  assert.deepEqual(sent, [4], 'the same state is not reported twice');
});

test('a state that arrives late cannot bring old secure text back', () => {
  const late = withoutStaleSecureText(view(5, [secureDialog]), 6);
  assert.equal(late.js_dialogs[0].message, '');
  assert.equal(late.js_dialogs[0].origin, '');
  assert.equal(late.js_dialogs[0].protection_pending, true);
  assert.notEqual(late.js_dialogs[0].secure, true);
  const current = withoutStaleSecureText(view(6, [secureDialog]), 6);
  assert.equal(current.js_dialogs[0].message, 'Your code is 4921');
});

test('the reporter redacts a late state and reports the newest number', () => {
  const f = frames(); const sent = [];
  const r = secureTextReporter((seq) => sent.push(seq), () => false, f.frame, f.cancel);
  r.accept(view(8, []));
  const late = r.accept(view(7, [secureDialog]));
  assert.equal(late.js_dialogs[0].protection_pending, true);
  f.run(); f.run();
  assert.deepEqual(sent, [8]);
});

test('a disposed reporter sends nothing', () => {
  const f = frames(); const sent = [];
  const r = secureTextReporter((seq) => sent.push(seq), () => false, f.frame, f.cancel);
  r.accept(view(2, []));
  r.dispose();
  f.run(); f.run();
  assert.deepEqual(sent, []);
});
