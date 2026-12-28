// A look, not a check (scratch branch only): a chat of a few hundred rows of different heights. It is loaded anew, scrolled by
// the wheel to its start and back, and a long reply streams in at the bottom and scrolled up. Every drawn frame is written down:
// how far the row under the reader's eye moved since the frame before.
import fs from 'node:fs';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { connectModel } from './local-model.mjs';
import { sendPrompt, untilLine, untilTrue } from './scenarios.mjs';

const TURNS = 150;

export async function longChat(ctx) {
  const { page } = ctx;
  const out = path.dirname(ctx.mockLog);
  const committed = (r) => r.msg === 'conversation commit';
  await connectModel(page, ctx.mock.port, 'openrouter', 'witness-pictures-not-a-secret');
  await page.getByRole('button', { name: /^Selected model for next message/ }).click();
  await page.locator('.gormlinComposer__modelChoice').filter({ hasText: 'witness-model', hasNotText: 'Image input not reported' }).first().click();
  for (let n = 1; n <= TURNS; n += 1) {
    const mark = ctx.log.mark();
    if (n % 15 === 0) {
      const chooser = page.waitForEvent('filechooser', { timeout: 10000 });
      await page.getByRole('button', { name: /^Attach file/ }).first().click();
      await (await chooser).setFiles(path.join(out, '01-setup-1-start.png'));
      await untilLine(ctx, mark, (r) => r.msg === 'image import reply' && r.state === 'ready', 30000);
    }
    await sendPrompt(ctx, n % 10 === 0 ? `WITNESS_CALLS ${JSON.stringify([1, 2, 3].map((k) => ({ name: 'exec', args: { command: `seq ${n * k}` } })))}` : `question ${n} WITNESS_TALL ${n}`);
    if (!await untilLine(ctx, mark, committed, 30000)) throw new Error(`turn ${n} did not end`);
  }
  await ctx.shot('long-chat');

  await page.addInitScript(() => {
    const seen = { phase: 'opening', frames: [] };
    window.witnessRead = seen;
    let last = null;
    let wheel = 0; // what the wheel asked for since the frame before
    addEventListener('wheel', (event) => { wheel += event.deltaY; }, { passive: true, capture: true });
    const channel = new MessageChannel(); // its message comes after the frame is drawn
    channel.port1.onmessage = () => {
      const scroller = document.querySelector('.transcriptViewport__scroller');
      if (!scroller) return;
      const box = scroller.getBoundingClientRect();
      const rows = [...scroller.querySelectorAll('[data-transcript-window-row-id]')];
      const again = last && rows.find((row) => row.dataset.transcriptWindowRowId === last.id);
      const moved = again ? Math.round((again.getBoundingClientRect().top - last.top) * 10) / 10 : null;
      const eye = box.top + box.height / 3;
      const row = rows.find((one) => { const r = one.getBoundingClientRect(); return r.top <= eye && r.bottom + 18 > eye; });
      last = row ? { id: row.dataset.transcriptWindowRowId, top: row.getBoundingClientRect().top } : null;
      seen.frames.push([seen.phase, Math.round(performance.now()), moved, Math.round(scroller.scrollTop), scroller.scrollHeight, Math.round(scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight), last?.id ?? '', wheel]);
      wheel = 0;
    };
    const frame = () => { channel.port2.postMessage(0); requestAnimationFrame(frame); };
    requestAnimationFrame(frame);
  });
  const phase = (name) => page.evaluate((value) => { window.witnessRead.phase = value; }, name);
  const at = () => page.evaluate(() => { const s = document.querySelector('.transcriptViewport__scroller'); return { top: s.scrollTop, bottom: s.scrollHeight - s.scrollTop - s.clientHeight, height: s.scrollHeight, older: /older/i.test(s.firstElementChild?.textContent?.slice(0, 80) ?? '') }; });
  await page.reload();
  await page.getByRole('button', { name: /^Selected model for next message: .*witness-model/ }).waitFor({ timeout: 60000 });
  await sleep(2000);
  await ctx.shot('after-reload');
  console.log(`after the reload ${JSON.stringify(await at())}`);

  await page.mouse.move(700, 400);
  await phase('up');
  let still = 0;
  for (let step = 0; step < 1500 && still < 25; step += 1) {
    const before = await at();
    await page.mouse.wheel(0, -400);
    await sleep(40);
    const now = await at();
    still = now.top <= 1 && now.height === before.height ? still + 1 : 0;
    if (step === 60) await ctx.shot('on-the-way-up');
  }
  await phase('start');
  await sleep(500);
  await ctx.shot('at-the-start');
  console.log(`at the start ${JSON.stringify(await at())}; first question there: ${await page.getByText('question 1 WITNESS_TALL 1', { exact: true }).isVisible().catch(() => false)}`);
  await phase('down');
  for (let step = 0; step < 1500 && (await at()).bottom > 1; step += 1) { await page.mouse.wheel(0, 400); await sleep(40); }
  await phase('end');
  await sleep(500);
  await ctx.shot('at-the-end-again');
  console.log(`at the end ${JSON.stringify(await at())}`);

  const stream = async (name, before) => {
    const mark = ctx.log.mark();
    await phase(`${name}-sent`);
    await sendPrompt(ctx, `${name} WITNESS_LONG 80`);
    await page.getByText('piece 5 of', { exact: false }).first().waitFor({ timeout: 30000 });
    if (before) await before();
    await phase(name);
    await sleep(3000);
    await ctx.shot(`${name}-while`);
    await untilLine(ctx, mark, committed, 60000);
    await sleep(500);
    await phase(`${name}-after`);
    await ctx.shot(`${name}-after`);
    console.log(`${name} ${JSON.stringify(await at())}`);
  };
  await stream('stream-at-the-bottom');
  await stream('stream-scrolled-up', async () => {
    await page.mouse.move(700, 400);
    for (let step = 0; step < 8; step += 1) { await page.mouse.wheel(0, -400); await sleep(60); }
    await sleep(500);
  });
  await untilTrue(async () => true, 100, '');
  const read = await page.evaluate(() => window.witnessRead.frames);
  fs.writeFileSync(path.join(out, 'frames.json'), JSON.stringify(read));
  for (const name of [...new Set(read.map((f) => f[0]))]) {
    const own = read.filter((f) => f[0] === name && f[2] !== null);
    const values = own.map((f) => f[2]);
    console.log(`frames ${name}: ${own.length}; moved from ${Math.min(...values)} to ${Math.max(...values)} px; against the wheel ${own.filter((f) => (name === 'up' && f[2] < -1) || (name === 'down' && f[2] > 1)).length}; largest distance from the end ${Math.max(...own.map((f) => f[5]))}`);
  }
}
