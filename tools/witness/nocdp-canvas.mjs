// Page canvas witness (ADR-0003, PR #104): drives the real browser tool through the
// mock model, samples the native window's pixels and the host log on one monotonic
// clock (nocdp-canvas-sampler.py), and keeps every browser receipt per step.
// Cases: WITNESS_CANVAS_CASES=c1,c2,c3,c4,c5 (default all). See README.md.
import fs from 'node:fs';
import path from 'node:path';
import { spawn, execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startCanvasFixtures } from './nocdp-canvas-pages.mjs';

const here = name => fileURLToPath(new URL(name, import.meta.url));
const now = () => Number(process.hrtime.bigint()) / 1e9; // CLOCK_MONOTONIC, same as the sampler's
const lines = file => fs.existsSync(file) ? fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l)) : [];
const KEEP = /^cef\.|^browser |navigation|document|tab |renderer|crash|panic/i;

function grid() {
  const points = [];
  for (let x = 64; x < 1024; x += 128) for (let y = 64; y < 768; y += 128) points.push(['g' + x + '_' + y, x, y]);
  // Named points inside the native Browser pane (page area starts near x=245, y=289 in the 1024x768 window):
  // pane_* are page background away from text, marker is the page's colour block.
  return points.concat([['pane_a', 900, 700], ['pane_b', 620, 640], ['marker', 470, 340]],
    JSON.parse(process.env.WITNESS_CANVAS_POINTS || '[]'));
}

export async function noCdpCanvas(ctx) {
  const out = path.dirname(ctx.mockLog);
  const cases = (process.env.WITNESS_CANVAS_CASES || 'c1,c2,c3,c4,c5').split(',');
  const server = await startCanvasFixtures(out);
  const origin = 'http://127.0.0.1:' + server.address().port;
  const marks = path.join(out, 'marks.jsonl');
  const mark = (what, extra = {}) => fs.appendFileSync(marks, JSON.stringify({ t: now(), wall: new Date().toISOString(), what, ...extra }) + '\n');
  const results = path.join(out, 'browser-results.jsonl');
  let failed = false;
  let sampler;

  async function browser(args, waitMs = 150000) {
    const before = lines(results).length;
    const m = ctx.log.mark();
    mark('send', { args });
    await sendPrompt(ctx, 'WITNESS_BROWSER ' + JSON.stringify(args));
    await untilTrue(() => ctx.log.after(m).some(r => r.msg === 'unit.end' && r.unit_kind === 'message.turn' &&
      r.outcome === 'completed' && r.effect_state === 'committed'), waitMs, 'committed turn for browser ' + args.action);
    const row = lines(results)[before] || null;
    mark('done', { action: args.action, content: String(row?.content ?? '').slice(0, 600) });
    console.log('browser', args.action, args.url || args.tab_id || '', '->', String(row?.content ?? 'no result').slice(0, 300));
    return row;
  }
  const tabId = row => /\\?"tab_id\\?"\s*:\s*\\?"([^"\\]+)/.exec(String(row?.content ?? ''))?.[1];
  const tabFor = (row, part) => {
    const re = /\\?"id\\?"\s*:\s*\\?"([^"\\]+)\\?"\s*,\s*\\?"url\\?"\s*:\s*\\?"([^"\\]+)/g;
    for (const m of String(row?.content ?? '').matchAll(re)) if (m[2].includes(part)) return m[1];
    return undefined;
  };
  async function step(label, work) {
    const m = ctx.log.mark();
    mark('step-start', { label });
    try {
      await work();
    } catch (e) {
      failed = true;
      console.log(label + ' attempt failed: ' + e.message);
    } finally {
      mark('step-end', { label });
      const records = ctx.log.after(m).filter(r => KEEP.test(r.msg || '') || r.level === 'ERROR' ||
        (r.msg === 'unit.end' && r.unit_kind === 'tool.call'));
      fs.writeFileSync(path.join(out, label + '-receipts.jsonl'), records.map(r => JSON.stringify(r)).join('\n') + '\n');
      for (const r of records.filter(r => /^cef\.(page_canvas|renderer)/.test(r.msg || ''))) {
        console.log(label, r.time, r.level, r.msg, 'handle=' + r.handle, 'browser_id=' + r.browser_id, 'phase=' + r.phase,
          'kind=' + r.page_kind, 'outcome=' + r.outcome, 'cause=' + (r.cause || ''), 'applied=' + (r.applied_argb || ''),
          r.renderer_cause ? 'renderer_cause=' + r.renderer_cause : '', r.renderer_exception ? 'renderer_exception=' + r.renderer_exception : '');
      }
      await ctx.shot(label).catch(() => {});
    }
  }
  const nav = route => browser({ action: 'navigate', url: origin + route });

  try {
    await step('c0-first-page', async () => {
      await nav('/c1/light-bg?slow=0');
      await sleep(1500);
      if (ctx.startNative) { // Windows: the driver opened the Browser stage at boot and owns the window sampler
        sampler = await ctx.startNative(out);
      } else {
        execFileSync('python3', [here('./nocdp-native-click.py'), ctx.display, '310', '90'], { timeout: 16000 });
        await sleep(1500);
        sampler = spawn('python3', [here('./nocdp-canvas-sampler.py'), ctx.display, out, ctx.log.file,
          JSON.stringify(grid()), '1700'], { stdio: ['ignore', 'inherit', 'inherit'] });
      }
      await sleep(1500);
    });
    if (cases.includes('c1')) {
      // slow: an image that holds the load event back; css: a stylesheet that holds the first paint back.
      const seq = [['dark-scheme', 2000, 0], ['light-scheme', 2000, 0], ['dark-scheme', 0, 0], ['dark-bg', 2000, 0], ['light-bg', 2000, 0],
        ['dark-bg', 0, 0], ['light-bg', 0, 1500], ['dark-bg', 0, 1500], ['light-scheme', 0, 1500], ['dark-scheme', 0, 1500]];
      for (const [i, [kind, slow, css]] of seq.entries()) {
        await step('c1-' + (i + 1) + '-' + kind + '-slow' + slow + '-css' + css, async () => {
          await nav('/c1/' + kind + '?slow=' + slow + '&css=' + css);
          await sleep(4000);
        });
      }
    }
    if (cases.includes('c2')) {
      let A, B;
      await step('c2-1-noload', async () => { await nav('/c2/noload'); await sleep(7000); });
      await step('c2-2-sibling-new-tab', async () => { await browser({ action: 'new_tab', url: origin + '/c1/dark-bg?slow=0' }); await sleep(4000); });
      const tabs = await browser({ action: 'list_tabs' });
      A = tabFor(tabs, '/c2/noload');
      B = tabFor(tabs, '/c1/dark-bg');
      console.log('c2 tabs A=' + A + ' B=' + B);
      await step('c2-3-nopaint', async () => { await browser({ action: 'switch_tab', tab_id: A }); await nav('/c2/nopaint'); await sleep(8000); });
      await step('c2-4-sibling-during-nopaint', async () => { await browser({ action: 'switch_tab', tab_id: B }); await nav('/c1/light-bg?slow=0'); await sleep(4000); });
      await step('c2-5-same-tab-usable', async () => { await browser({ action: 'switch_tab', tab_id: A }); await nav('/c1/dark-scheme?slow=0'); await sleep(4000); });
      await step('c2-6-busy-after-load', async () => { await nav('/c2/busy?ms=5000'); await sleep(9000); });
      await step('c2-7-usable-after-busy', async () => { await nav('/c1/light-bg?slow=0'); await sleep(3000); });
      await step('c2-8-close-sibling', async () => { await browser({ action: 'close_tab', tab_id: B }); await sleep(2000); });
    }
    if (cases.includes('c3')) {
      const reports = path.join(out, 'page-reports.jsonl');
      for (const name of ['globals', 'override-dark', 'override-light', 'override-mm', 'proto-dark', 'throw-dark']) {
        await step('c3-' + name, async () => {
          const before = lines(reports).length;
          await nav('/c3/' + name);
          await untilTrue(() => lines(reports).length > before, 20000, 'page report from /c3/' + name);
          await sleep(500);
        });
      }
      await step('c3-stock-playwright', async () => {
        const before = lines(reports).length;
        const stock = await ctx.page.context().browser().newPage();
        try {
          await stock.goto(origin + '/c3/globals?src=stock-playwright');
          await untilTrue(() => lines(reports).length > before, 20000, 'stock page report');
        } finally { await stock.close(); }
      });
    }
    if (cases.includes('c4')) {
      await step('c4-rapid-x10', async () => {
        const fixtures = path.join(out, 'fixture.jsonl');
        await nav('/c4/step?i=0&run=1');
        await untilTrue(() => lines(fixtures).some(r => r.url === '/c4/step?i=10&run=1'), 60000, 'C4 chain reached i=10');
        await sleep(6000);
      });
    }
    if (cases.includes('c5')) {
      for (const [label, route] of [['c5-a-close-during-load', '/c5/nopaint?css=15000'], ['c5-b-close-empty', '/c5/empty'],
        ['c5-c-close-slow-dark', '/c1/dark-scheme?slow=1500'], ['c5-d-close-busy-after-load', '/c5/busy?ms=8000'],
        // The close lands ~4.5 s after new_tab returns; load end at ~3.8 s puts it between dispatch and the 2.4 s timeout.
        ['c5-e-close-after-dispatch', '/c5/busy?ms=8000&slow=3800']]) {
        await step(label, async () => {
          const opened = await browser({ action: 'new_tab', url: origin + route });
          await browser({ action: 'close_tab', tab_id: tabId(opened) });
          await sleep(4000);
        });
      }
    }
    if (cases.includes('c6')) {
      // Repeat: a dark page that paints nothing for 6 s, opened in a new tab; the pane shows the canvas meanwhile.
      for (let i = 1; i <= 5; i++) {
        await step('c6-newtab-dark-nopaint-' + i, async () => {
          const opened = await browser({ action: 'new_tab', url: origin + '/c5/nopaint?css=6000&n=' + i });
          await sleep(8000);
          await browser({ action: 'close_tab', tab_id: tabId(opened) });
          await sleep(1500);
        });
      }
    }
    if (!ctx.startNative) {
      await step('nocdp-listeners', async () => {
        // Every process of this run (found by its scratch HOME), its command line and its TCP listeners.
        const text = execFileSync('bash', [here('./nocdp-canvas-listeners.sh'), process.env.HOME], { encoding: 'utf8', timeout: 30000 });
        fs.writeFileSync(path.join(out, 'nocdp-listeners.txt'), text);
        console.log(text.split('\n').filter(l => /^(listener|probe|flag|summary)/.test(l)).join('\n'));
      });
    }
  } finally {
    if (sampler?.stopNative) await sampler.stopNative();
    if (sampler && sampler.exitCode === null) {
      sampler.kill('SIGTERM');
      await new Promise(resolve => { sampler.once('exit', resolve); setTimeout(resolve, 5000); });
    }
    await new Promise(resolve => { server.close(resolve); server.closeAllConnections(); });
    const bad = ctx.log.all().filter(r => /^cef\.renderer\.terminated|panic|double.?free|segfault/i.test(r.msg || '') || r.level === 'ERROR');
    fs.writeFileSync(path.join(out, 'crash-and-error-lines.jsonl'), bad.map(r => JSON.stringify(r)).join('\n') + '\n');
    console.log('crash/error lines in host log: ' + bad.length);
  }
  if (failed) throw new Error('One or more page canvas steps did not finish. See the per-step receipts.');
}
