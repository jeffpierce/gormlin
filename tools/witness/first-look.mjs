// Scratch only: how often is a screenshot of a page that is not on the screen something else than the page? The same page
// colour in three ways: plain, with text that fades in (it draws no content for a while), and with a busy script.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { sendPrompt, untilLine } from './scenarios.mjs';

const ROUNDS = 5;
const body = {
  plain: () => '',
  fade: () => '<style>@keyframes in{from{opacity:0}to{opacity:1}} body{animation:in 1.5s;font-size:40px}</style>Some text',
  busy: () => '<script>const end = performance.now() + 350; while (performance.now() < end);</script>',
};

export async function firstLook(ctx) {
  const out = path.dirname(ctx.mockLog);
  const server = http.createServer((req, res) => {
    const [, kind, r, g, b] = req.url.split('/');
    if (!body[kind]) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'content-type': 'text/html' }).end(`<!doctype html><title>${kind}</title><style>html{background:rgb(${r},${g},${b})}</style>${body[kind]()}`);
  });
  await new Promise((up) => server.listen(0, '127.0.0.1', up));
  const bad = {};
  let n = 0;
  for (let round = 0; round < ROUNDS; round += 1) {
    for (const kind of Object.keys(body)) {
      n += 1;
      await ctx.restartApp(); // each look is the first of its app, at a tab that was never shown
      const want = [[255, 0, 200], [48, 255, 0], [0, 80, 255], [255, 160, 0]][n % 4];
      const t = ctx.log.mark();
      const url = `http://127.0.0.1:${server.address().port}/${kind}/${want.join('/')}`;
      await sendPrompt(ctx, `WITNESS_CALLS ${JSON.stringify([{ name: 'browser', args: { action: 'navigate', url } }, { name: 'browser', args: { action: 'screenshot' } }])}`);
      const done = await untilLine(ctx, t, (r) => (r.msg === 'browser action completed' && r.action === 'screenshot') || r.msg === 'browser capture failed', 30000);
      const lines = ctx.log.after(t);
      const commit = lines.find((r) => r.msg === 'cef.native_navigation' && r.phase === 'document_commit' && r.browser_id !== 1);
      const lent = lines.find((r) => r.msg === 'cef.capture.hidden');
      let got = null;
      if (done?.uri) {
        const digest = done.uri.split('/').pop();
        const file = path.join(ctx.dataRoot, 'objects', 'sha256', digest.slice(0, 2), digest.slice(2, 4), digest);
        got = await ctx.page.evaluate(async (data) => {
          const image = await createImageBitmap(await (await fetch(`data:image/jpeg;base64,${data}`)).blob());
          const canvas = new OffscreenCanvas(image.width, image.height).getContext('2d');
          canvas.drawImage(image, 0, 0);
          return [[0.3, 0.3], [0.5, 0.5], [0.9, 0.9]].map(([x, y]) => [...canvas.getImageData(image.width * x, image.height * y, 1, 1).data].slice(0, 3));
        }, fs.readFileSync(file).toString('base64'));
        if (!got.every((p) => p.every((v, i) => Math.abs(v - want[i]) <= 14))) {
          (bad[kind] ??= []).push(got[1].join(','));
          fs.copyFileSync(file, path.join(out, `wrong-${String(n).padStart(2, '0')}-${kind}.jpg`));
        }
      }
      const at = (r) => (r ? new Date(r.time) - new Date(commit?.time) : null);
      console.log(`look ${n} ${kind}: wanted ${want} got ${JSON.stringify(got?.[1])} ${done?.uri ? '' : done?.cause ?? 'no picture'} lent ${lent?.lent_ms} ms, picture ${at(lent)} ms after the commit`);
      await untilLine(ctx, t, (r) => r.msg === 'conversation commit', 30000);
    }
  }
  server.close();
  console.log(`looks ${n}; wrong ${JSON.stringify(Object.fromEntries(Object.keys(body).map((k) => [k, `${bad[k]?.length ?? 0} of ${ROUNDS}`])))}; colours ${JSON.stringify(bad)}`);
}
