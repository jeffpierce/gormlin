import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const source = await readFile(new URL('./chatFirstPaint.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { firstPaintVerdict, createFirstPaintEmitter, firstPaintEvent, firstPaintFallbackMs } =
  await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);

const base = { activeId: null, hydrated: false, messages: 0, settled: false, stateError: '', unavailable: [] };

/** A scheduler the test drives by hand: frames run on step(), timers on advance(). */
function manual() {
  let frames = []; let timers = []; let now = 0;
  return {
    frame: (run) => { const entry = { run }; frames.push(entry); return () => { frames = frames.filter((f) => f !== entry); }; },
    timer: (run, ms) => { const entry = { run, at: now + ms }; timers.push(entry); return () => { timers = timers.filter((t) => t !== entry); }; },
    step() { const due = frames; frames = []; due.forEach((f) => f.run()); },
    advance(ms) { now += ms; const due = timers.filter((t) => t.at <= now); timers = timers.filter((t) => t.at > now); due.forEach((t) => t.run()); },
    pending: () => frames.length + timers.length,
  };
}
const ok = { outcome: 'ok', conversationId: 'c1', messages: 3, cause: '' };

test('no verdict while the transcript is still loading', () => {
  assert.equal(firstPaintVerdict(base), null);
  assert.equal(firstPaintVerdict({ ...base, activeId: 'c1', hydrated: false }), null);
  assert.equal(firstPaintVerdict({ ...base, settled: false, unavailable: [] }), null);
});

test('a hydrated chat is ok, with its row count; an empty one is ok with zero rows', () => {
  assert.deepEqual(firstPaintVerdict({ ...base, activeId: 'c1', hydrated: true, messages: 7 }), { outcome: 'ok', conversationId: 'c1', messages: 7, cause: '' });
  assert.deepEqual(firstPaintVerdict({ ...base, activeId: 'fresh', hydrated: true, messages: 0, settled: true }),
    { outcome: 'ok', conversationId: 'fresh', messages: 0, cause: '' });
});

test('a failed hydrate, an unreadable window state, or no active chat after restore is a failed verdict with the cause', () => {
  const failedTab = firstPaintVerdict({ ...base, unavailable: [{ id: 'c9', reason: 'host timed out' }] });
  assert.deepEqual(failedTab, { outcome: 'failed', conversationId: 'c9', messages: 0, cause: 'host timed out' });
  assert.equal(firstPaintVerdict({ ...base, stateError: 'saved state unreadable' }).cause, 'saved state unreadable');
  assert.equal(firstPaintVerdict({ ...base, settled: true }).outcome, 'failed');
  // A tab that failed while another chat is already painting does not turn that chat's paint into a failure.
  assert.equal(firstPaintVerdict({ ...base, activeId: 'c1', hydrated: true, unavailable: [{ id: 'c9', reason: 'x' }] }).outcome, 'ok');
  // A failure of the shown, not yet hydrated tab is reported against that tab.
  assert.equal(firstPaintVerdict({ ...base, activeId: 'c1', unavailable: [{ id: 'c1', reason: 'gone' }] }).conversationId, 'c1');
});

test('sends nothing at arm time, then once after the second frame (commit, frame, painted frame)', () => {
  const s = manual(); const sent = [];
  const e = createFirstPaintEmitter(s);
  e.arm(ok, (r) => sent.push(r));
  assert.equal(sent.length, 0, 'not at commit');
  s.step();
  assert.equal(sent.length, 0, 'the first frame callback runs before the paint');
  s.step();
  assert.equal(sent.length, 1);
  assert.equal(sent[0].paint, 'frame');
  assert.equal(sent[0].verdict.conversationId, 'c1');
  assert.equal(s.pending(), 0, 'the fallback timer is cancelled once the frame sent');
});

test('fires once per page: later arms, repeated frames and the old timer send nothing more', () => {
  const s = manual(); const sent = [];
  const e = createFirstPaintEmitter(s);
  e.arm(ok, (r) => sent.push(r)); e.arm(ok, (r) => sent.push(r));
  s.step(); s.step(); s.step(); s.advance(10_000);
  e.arm(ok, (r) => sent.push(r)); s.step(); s.step(); s.advance(10_000);
  assert.equal(sent.length, 1);
  assert.equal(e.sent(), true);
});

test('an empty conversation and a failed hydrate send like any other', () => {
  for (const verdict of [{ outcome: 'ok', conversationId: 'fresh', messages: 0, cause: '' }, { outcome: 'failed', conversationId: 'c9', messages: 0, cause: 'boom' }]) {
    const s = manual(); const sent = [];
    createFirstPaintEmitter(s).arm(verdict, (r) => sent.push(r));
    s.step(); s.step();
    assert.deepEqual(sent.map((r) => r.verdict.outcome), [verdict.outcome]);
  }
});

test('a window that runs no frames still tells the host, by the fallback timer', () => {
  const s = manual(); const sent = [];
  createFirstPaintEmitter(s).arm(ok, (r) => sent.push(r));
  s.advance(firstPaintFallbackMs - 1); assert.equal(sent.length, 0);
  s.advance(1);
  assert.equal(sent.length, 1); assert.equal(sent[0].paint, 'timer');
  s.step(); s.step(); assert.equal(sent.length, 1);
});

test('unmounting before the frame cancels the wait; the next mount still sends, once', () => {
  const s = manual(); const sent = [];
  const e = createFirstPaintEmitter(s);
  e.arm(ok, (r) => sent.push(r)); s.step();
  e.disarm();
  assert.equal(s.pending(), 0);
  s.step(); s.advance(10_000); assert.equal(sent.length, 0);
  e.arm(ok, (r) => sent.push(r)); s.step(); s.step();
  assert.equal(sent.length, 1);
  e.disarm(); assert.equal(e.sent(), true);
});

test('the event carries the fields the host log shows, and a failure goes out at warn with its cause', () => {
  const good = firstPaintEvent({ verdict: ok, paint: 'frame' }, 812.4, 'desktop', 1234.6);
  assert.deepEqual(good, { level: 'info', event: 'chat.first_paint', surface: 'chat', conversation_id: 'c1',
    fields: { outcome: 'ok', conversation_id: 'c1', messages: 3, ms_since_navigation: 1235, ms_since_ready: 812.4, surface: 'desktop', paint: 'frame' } });
  const bad = firstPaintEvent({ verdict: { outcome: 'failed', conversationId: null, messages: 0, cause: 'no active conversation after restore' }, paint: 'timer' }, 5, 'browser_view', 9);
  assert.equal(bad.level, 'warn'); assert.equal(bad.cause, 'no active conversation after restore');
  assert.equal('conversation_id' in bad, false); assert.equal(bad.fields.conversation_id, null); assert.equal(bad.fields.surface, 'browser_view');
  assert.ok(Object.keys(good.fields).length <= 16);
});
