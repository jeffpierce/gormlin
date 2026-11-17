// The page's display clock: one timer per period shared by every row, none while nothing is shown or the window is hidden.
//   cd frontend && node --test "tests/now-ticker.test.mjs"
// nowTicker.ts has no imports and only erasable types, so Node loads it directly; no build tool is needed.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createNowTicker, MINUTE_MS, SECOND_MS } from '../src/control-plane/nowTicker.ts';

function fakeWindow() {
  let clock = 1_000_000, visible = true, nextHandle = 1;
  const timers = new Map(); const visibility = new Set();
  const env = {
    now: () => clock,
    setInterval: (tick, periodMs) => { const handle = nextHandle++; timers.set(handle, { tick, periodMs, due: clock + periodMs }); return handle; },
    clearInterval: (handle) => { timers.delete(handle); },
    visible: () => visible,
    onVisibility: (changed) => { visibility.add(changed); return () => { visibility.delete(changed); }; },
  };
  // Moves the clock and fires each live timer once for every period that ended on the way.
  const advance = (ms) => {
    const until = clock + ms;
    for (const [handle, timer] of [...timers]) {
      while (timers.get(handle) === timer && timer.due <= until) { clock = timer.due; timer.due += timer.periodMs; timer.tick(); }
    }
    clock = until;
  };
  const setVisible = (next) => { visible = next; for (const changed of [...visibility]) changed(); };
  return { env, timers, visibility, advance, setVisible };
}

test('every subscriber of a period shares one timer, and the last one to leave stops it', () => {
  const w = fakeWindow(); const ticker = createNowTicker(w.env);
  const seen = [[], [], []];
  const stops = seen.map((list) => ticker.subscribe(SECOND_MS, (now) => list.push(now)));
  assert.equal(w.timers.size, 1, 'three rows, one timer');
  w.advance(SECOND_MS);
  assert.deepEqual(seen.map((list) => list.length), [1, 1, 1]);
  stops[0](); stops[1]();
  assert.equal(w.timers.size, 1, 'one row still shows the time');
  stops[2]();
  assert.equal(w.timers.size, 0, 'nothing shown, nothing ticks');
  assert.equal(w.visibility.size, 0, 'the visibility listener goes with the last subscriber');
  w.advance(SECOND_MS);
  assert.deepEqual(seen.map((list) => list.length), [1, 1, 1]);
});

test('a minute display ticks once a minute, apart from the seconds clock', () => {
  const w = fakeWindow(); const ticker = createNowTicker(w.env);
  let minutes = 0, seconds = 0;
  const stopMinute = ticker.subscribe(MINUTE_MS, () => { minutes += 1; });
  const stopSecond = ticker.subscribe(SECOND_MS, () => { seconds += 1; });
  assert.equal(ticker.running(), 2);
  for (let i = 0; i < 59; i += 1) w.advance(SECOND_MS);
  assert.equal(seconds, 59);
  assert.equal(minutes, 0, '"12m" does not change in the first 59 seconds');
  w.advance(SECOND_MS);
  assert.equal(minutes, 1, 'and changes once at the minute');
  w.advance(MINUTE_MS);
  assert.equal(minutes, 2); assert.equal(seconds, 120);
  stopMinute(); stopSecond();
  assert.equal(ticker.running(), 0);
});

test('a hidden window runs no timer; shown again it ticks once at once and resumes', () => {
  const w = fakeWindow(); const ticker = createNowTicker(w.env);
  const seen = [];
  const stop = ticker.subscribe(SECOND_MS, (now) => seen.push(now));
  w.setVisible(false);
  assert.equal(w.timers.size, 0, 'hidden: no timer');
  w.advance(SECOND_MS); w.advance(SECOND_MS);
  assert.equal(seen.length, 0);
  w.setVisible(true);
  assert.equal(seen.length, 1, 'the text is brought current the moment the window shows');
  assert.equal(w.timers.size, 1);
  w.advance(SECOND_MS);
  assert.equal(seen.length, 2);
  stop();
});

test('a subscription made while hidden starts no timer until the window shows', () => {
  const w = fakeWindow(); const ticker = createNowTicker(w.env);
  w.setVisible(false);
  let ticks = 0;
  const stop = ticker.subscribe(SECOND_MS, () => { ticks += 1; });
  assert.equal(w.timers.size, 0);
  w.setVisible(true);
  assert.equal(ticks, 1); assert.equal(w.timers.size, 1);
  stop(); stop();
  assert.equal(w.timers.size, 0, 'a second unsubscribe is harmless');
});
