// Find in page, with real keys in the app's own window (xdotool). Every page reports what it shows: the hits that stand
// in its visible part, and its selection. Until Dec 28 2026 the hits were counted and the page stayed where it was (CEF
// issue #4372, tools/ceffindscroll), and after a click in the page Ctrl+F opened the bar but the letters went to the page.
import { execFileSync, spawn } from 'node:child_process';
import http from 'node:http';
import path from 'node:path';
import { mac, sleep } from './lib.mjs';
import { report, untilLine, untilTrue } from './scenarios.mjs';

const HITS = { 120: 'first', 300: 'second', 700: 'last' };
const lines = Array.from({ length: 900 }, (_, i) => `<p>Line ${i + 1}. ${HITS[i + 1] ? `Here a <b id="${HITS[i + 1]}">heron</b> stands, the ${HITS[i + 1]} one.` : 'Plain words.'}</p>`).join('');
const page = (name, style, body, script = '') => `<!doctype html><meta charset="utf-8"><title>${name}</title>
  <style>body { margin: 0; background: #14161b; color: #d6d9e0; font: 16px/24px sans-serif } p { margin: 0; padding: 0 16px } ${style}</style>${body}<script>onerror = (what) => { navigator.sendBeacon('/state', JSON.stringify({ page: '${name}', seen: [], error: what })); };</script><script>${script}
  setInterval(() => { const seen = [...document.querySelectorAll('b')].filter((b) => { const r = b.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; }).map((b) => b.id);
    navigator.sendBeacon('/state', JSON.stringify({ page: '${name}', seen, selected: String(getSelection()), own: document.title, row: [...document.querySelectorAll('.row')].find((r) => r.getBoundingClientRect().bottom > 0)?.textContent.slice(0, 8) })); }, 100);</script>`;
// A long chat: 400 rows of different heights in a scroller, only those near its visible part in the document. It stands
// at its end; the osprey is in row 12.
const rows = `
  const N = 400, box = document.getElementById('box'), all = document.getElementById('all'), high = Array(N).fill(90);
  const text = (i) => 'Row ' + i + '. ' + (i === 12 ? 'Here an <b id="far">osprey</b> stands. ' : '') + 'Words that fill the row. '.repeat(1 + (i * 7) % 23);
  let wanted = false;
  const draw = () => { wanted = false;
    for (let round = 0; round < 4; round++) {
      let top = 0, first = 0; while (first < N - 1 && top + high[first] < box.scrollTop - 300) top += high[first++];
      all.textContent = ''; let y = top, i = first; const rows = [];
      for (; i < N && y < box.scrollTop + box.clientHeight + 300; i++) { const d = document.createElement('div'); d.className = 'row'; d.style.top = y + 'px'; d.innerHTML = text(i); all.append(d); rows.push([i, d]); y += high[i]; }
      let same = true; for (const [k, d] of rows) if (d.offsetHeight !== high[k]) { high[k] = d.offsetHeight; same = false; }
      all.style.height = high.reduce((a, b) => a + b, 0) + 'px';
      if (same) break;
    } };
  box.onscroll = () => { if (!wanted) { wanted = true; requestAnimationFrame(draw); } };
  draw(); for (let k = 0; k < 5; k++) { box.scrollTop = 1e9; draw(); }`;
const PAGES = {
  '/rows': page('rows', 'html, body { height: 100%; overflow: hidden } #box { height: 100vh; overflow: auto } #all { position: relative } .row { position: absolute; left: 0; right: 0; padding: 10px 16px; box-sizing: border-box }', '<div id="box"><div id="all"></div></div>', rows),
  '/window': page('window', '', lines),
  '/box': page('box', 'body { height: 100vh; overflow: hidden } div { height: 100vh; overflow: auto }', `<div>${lines}</div>`),
  '/own': page('own', '', lines, 'onkeydown = (e) => { if (e.ctrlKey && e.key === "f") { e.preventDefault(); document.title = "the page took the key"; } };'),
};

export async function findInPage(ctx) {
  if (mac) { console.log('find-in-page: Linux only, xdotool presses the keys'); return; }
  const states = {}; // what each page said last; a page in the background goes on reporting
  let state = {};
  const server = http.createServer(async (req, res) => {
    let body = '';
    for await (const chunk of req.setEncoding('utf8')) body += chunk;
    if (req.url === '/state') { const said = JSON.parse(body); Object.assign(states[said.page] ??= {}, said); return res.end(); }
    res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }).end(PAGES[req.url] || '');
  });
  await new Promise((up) => server.listen(0, '127.0.0.1', up));
  const env = { ...process.env, DISPLAY: ctx.display };
  const x = (...args) => execFileSync('xdotool', args.map(String), { env, encoding: 'utf8' });
  const key = (...keys) => x('key', '--delay', 60, ...keys);
  const t0 = ctx.log.mark(), needed = {};
  // Opens a page in a tab of its own, as a link from another program does, and clicks into it.
  const open = async (name) => {
    spawn(path.join(ctx.pkg, 'gormlin'), ['--data-root', ctx.dataRoot, `http://127.0.0.1:${server.address().port}/${name}`], { env, stdio: 'ignore' });
    await untilTrue(() => states[name], 30000, `the page ${name}`);
    state = states[name];
    await sleep(1500);
    const [, id] = /(\d+)/.exec(x('search', '--onlyvisible', '--name', '^Gormlin$'));
    const [, left, top, width, height] = /X=(-?\d+)\s+Y=(-?\d+)[\s\S]*WIDTH=(\d+)\s+HEIGHT=(\d+)/.exec(x('getwindowgeometry', '--shell', id)).map(Number);
    x('mousemove', left + Math.round(width * 0.7), top + Math.round(height * 0.7), 'click', 1);
    await sleep(500);
  };
  const shows = async (what, id) => {
    needed[what] = await untilTrue(() => state.seen.length === 1 && state.seen[0] === id, 5000, what).then(() => true, () => false);
    console.log(`${what}: ${JSON.stringify(state)}`);
  };
  const nowhere = async (where, stands) => {
    const t = ctx.log.mark();
    key('Return');
    const line = await untilLine(ctx, t, (r) => r.msg === 'browser find through unloaded rows', 60000);
    await sleep(500);
    console.log(`rows, a word that is nowhere, ${where}: ${line?.outcome} after ${line?.steps} steps, ${line?.elapsed_ms} ms; ${JSON.stringify(state)}`);
    needed[`rows: a word that is nowhere leaves the page where it was, ${where}`] = line?.outcome === 'nowhere' && stands();
  };
  try {
    for (const name of ['window', 'box']) {
      await open(name);
      key('ctrl+f'); await sleep(700);
      x('type', '--delay', 40, 'heron');
      await shows(`${name}: typing goes to the first hit`, 'first');
      key('Return'); await shows(`${name}: Enter goes to the second`, 'second');
      key('Return'); await shows(`${name}: Enter goes to the last`, 'last');
      key('Return'); await shows(`${name}: Enter starts again at the first`, 'first');
      key('shift+Return'); await shows(`${name}: Shift+Enter goes back round to the last`, 'last');
      key('Escape');
      needed[`${name}: Escape leaves the hit selected`] = await untilTrue(() => state.selected === 'heron', 5000, 'the selection').then(() => true, () => false);
      key('ctrl+f'); await sleep(700);
      key('Return'); await shows(`${name}: the bar opened again still has the word`, 'first');
      key('Escape');
    }
    await open('rows');
    key('ctrl+f'); await sleep(700);
    x('type', '--delay', 40, 'osprey'); await sleep(1500);
    needed['rows: typing looks at the loaded rows alone'] = /^Row 39/.test(state.row);
    const bottom = state.row;
    x('type', 'x'); await sleep(500);
    await nowhere('at the end', () => state.row === bottom);
    key('BackSpace'); await sleep(1000);
    key('Return');
    needed['rows: Enter finds the word in a row that was not loaded'] = await untilTrue(() => state.seen[0] === 'far', 40000, 'the osprey').then(() => true, () => false);
    console.log(`rows, found: ${JSON.stringify(state)}`);
    key('ctrl+a'); x('type', '--delay', 40, 'ospreyx'); await sleep(1000);
    await nowhere('near the start', () => state.seen[0] === 'far');
    key('Escape');
    await open('own');
    key('ctrl+f');
    needed['a page with a find of its own gets Ctrl+F'] = await untilTrue(() => state.own === 'the page took the key', 5000, 'the key').then(() => true, () => false);
  } finally { server.close(); }
  report(ctx, 'find-in-page', t0, {}, needed);
}
