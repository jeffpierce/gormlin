// An outage that goes quiet is over (a later failure starts a new one), and each cause logs at the level jeff:215 gives it:
// Debug in detail, Info it happened, Warn about to break, Error broke.
import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const helpers = await server.ssrLoadModule('/src/artifacts/artifactHelpers.ts');
const diagnostics = await server.ssrLoadModule('/src/diagnostic/metadataRing.ts');
const gate = await server.ssrLoadModule('/src/artifacts/artifactFailureGate.ts');
const parse = await server.ssrLoadModule('/src/shell/artifactResultParse.ts');

const receipt = (id) => ({ id, version: 1, title: 'Pic', family: 'image', media_type: 'image/png', filename: 'p.png', language: '', digest: id.repeat(64).slice(0, 64),
  size: 12, uri: `gormlin-objects://sha256/aa/aa/${id}`, conversation: 'c' });
const A = receipt('a'); const B = receipt('b');

const realNow = Date.now;
let clock = 1_800_000_000_000;
const start = () => { Date.now = () => clock; gate.resetRenderFailureGate(); return diagnostics.readDiagnosticMetadata().length; };
const stop = () => { Date.now = realNow; gate.resetRenderFailureGate(); };
const rows = (before) => diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind.startsWith('artifact.render_'));
const levels = (before) => rows(before).map((row) => `${row.level}:${row.kind.replace('artifact.render_', '')}`);

test('an outage that warned, then went quiet while other previews arrived, is closed, and the same cause failing later warns again', () => {
  const before = start();
  try {
    for (let i = 0; i < 3; i += 1) { helpers.artifactFailure(A, 'image_load_failed'); clock += 1000; }
    assert.deepEqual(levels(before), ['debug:failed', 'debug:failed', 'debug:failed', 'warn:failed']);
    for (let i = 0; i < 10; i += 1) helpers.artifactPreviewArrived();
    clock += 2 * 3600_000; // two hours of nothing failing
    for (let i = 0; i < 3; i += 1) { helpers.artifactFailure(B, 'image_load_failed'); clock += 1000; }
    const all = rows(before);
    const recovered = all.filter((row) => row.kind === 'artifact.render_recovered');
    assert.equal(recovered.length, 1);
    assert.equal(recovered[0].fields.recovered_by, 'quiet');
    assert.equal(recovered[0].fields.outage_failures, 3);
    assert.deepEqual(all.slice(4).map((row) => row.level), ['info', 'debug', 'debug', 'debug', 'warn']);
    const second = all[all.length - 1];
    assert.equal(second.fields.outage_failures, 3);
    assert.equal(second.fields.warned_after, 'failures');
  } finally { stop(); }
});

test('two failures of one cause hours apart are not one outage and do not warn on duration', () => {
  const before = start();
  try {
    helpers.artifactFailure(A, 'image_load_failed');
    clock += 2 * 3600_000;
    helpers.artifactFailure(B, 'image_load_failed');
    assert.deepEqual(levels(before), ['debug:failed', 'debug:failed']);
    assert.equal(rows(before)[1].fields.outage_failures, 1);
  } finally { stop(); }
});

test('a slow outage still warns on duration: failures under 30 s apart that add up to 30 s or more', () => {
  const before = start();
  try {
    helpers.artifactFailure(A, 'image_load_failed');
    clock += 20_000; helpers.artifactFailure(B, 'image_load_failed');
    assert.deepEqual(levels(before), ['debug:failed', 'debug:failed']);
    clock += 20_000; helpers.artifactFailure(A, 'image_load_failed');
    assert.deepEqual(levels(before), ['debug:failed', 'debug:failed', 'debug:failed', 'warn:failed']);
  } finally { stop(); }
});

test('the artifact page\'s own script error and blocked navigation are INFO with the cause, never an outage WARN', () => {
  const before = start();
  try {
    for (let i = 0; i < 5; i += 1) { helpers.artifactFailure(A, 'page_script_exception'); helpers.artifactFailure(A, 'navigation_blocked'); }
    const all = rows(before);
    assert.equal(all.length, 10);
    assert.deepEqual([...new Set(all.map((row) => row.level))], ['info']);
    assert.deepEqual([...new Set(all.map((row) => row.fields.cause))].sort(), ['navigation_blocked', 'page_script_exception']);
    // Not an outage: nothing to recover from, and a later real outage of another cause is untouched.
    for (let i = 0; i < 3; i += 1) helpers.artifactFailure(A, 'image_load_failed');
    assert.equal(rows(before).filter((row) => row.level === 'warn').length, 1);
  } finally { stop(); }
});

test('the mermaid script failing to load is one ERROR per page load, with the reason; a bad diagram source stays fallout', () => {
  const before = start();
  try {
    const cause = Object.assign(new Error('mermaid_script_load_failed'), { detail: 'Failed to fetch dynamically imported module' });
    helpers.artifactFailure(A, cause); helpers.artifactFailure(B, cause); helpers.artifactFailure(A, cause);
    const errors = rows(before).filter((row) => row.level === 'error');
    assert.equal(errors.length, 1);
    assert.equal(errors[0].fields.cause, 'mermaid_script_load_failed');
    assert.match(errors[0].fields.detail, /dynamically imported/);
    assert.equal(rows(before).length, 1, 'no debug lines or outage for it');
    const bad = diagnostics.readDiagnosticMetadata().length;
    for (let i = 0; i < 3; i += 1) helpers.artifactFailure(A, new Error('Parse error on line 2'));
    assert.deepEqual(levels(bad), ['debug:failed', 'debug:failed', 'debug:failed', 'warn:failed']);
  } finally { stop(); }
});

test('an unreadable receipt and an unreadable tool result are ERROR where detected, once each', () => {
  const before = start();
  try {
    gate.reportRenderFailure('receipt_invalid', 'shell', { digest: 'x'.repeat(64), family: 'image', size: 3, surface: 'artifacts_tab' });
    gate.reportRenderFailure('receipt_invalid', 'shell', { digest: 'x'.repeat(64), family: 'image', size: 3, surface: 'artifacts_tab' }); // a list refresh
    helpers.artifactFailure(A, new Error('receipt_invalid')); // the viewer's version switch
    const text = '{"schema":"gormlin.artifact.receipt.v1","nonsense":true}';
    assert.equal(parse.artifactToolResult('artifact', text), null);
    assert.equal(parse.artifactToolResult('artifact', text), null);
    const all = rows(before);
    assert.deepEqual(all.map((row) => `${row.level}:${row.fields.cause}`), ['error:receipt_invalid', 'error:receipt_invalid', 'error:card_parse_failed']);
  } finally { stop(); }
});

test('image and media loads, http errors and preview or list fetches stay fallout: DEBUG each, one WARN per outage', () => {
  const before = start();
  try {
    for (const [cause, stage] of [['image_load_failed', 'draw'], ['video_load_failed', 'draw'], ['http_503', 'preview'], ['list_failed', 'list']]) {
      for (let i = 0; i < 3; i += 1) gate.reportRenderFailure(cause, 'chat', { digest: 'd', family: 'image', size: 1 }, stage);
    }
    const all = rows(before);
    assert.equal(all.filter((row) => row.level === 'warn').length, 4);
    assert.equal(all.filter((row) => row.level === 'debug').length, 12);
    assert.equal(all.filter((row) => row.level === 'error' || row.level === 'info').length, 0);
  } finally { stop(); }
});
