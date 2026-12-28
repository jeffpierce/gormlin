// Scratch walk (not for main): an agent reads a page while the person switches tabs and resizes the window.
import http from 'node:http';
import path from 'node:path';
import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
import { sleep } from './lib.mjs';
import { sendPrompt, untilLine, report } from './scenarios.mjs';

const ROWS = 400;
const COLORS = { WANTED: 'rgb(255, 0, 200)', OTHER: 'rgb(48, 255, 0)' };
const pageOf = (name) => `<!doctype html><meta charset="utf-8"><title>${name}</title><style>html{background:${COLORS[name]}}</style><main>${Array.from({ length: ROWS }, (_, i) => `<h2>${name} part ${i}</h2><p>${name}-LINE-${i}</p><button>${name} button ${i}</button>`).join('')}<p>${name}-END</p></main>`;

export async function readWhileSwitching(ctx) {
  const server = http.createServer((req, res) => res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }).end(pageOf(req.url.startsWith('/other') ? 'OTHER' : 'WANTED')));
  await new Promise((up) => server.listen(0, '127.0.0.1', up));
  const at = `http://127.0.0.1:${server.address().port}`;
  const x = (...a) => execFileSync(a[0], a.slice(1), { env: { ...process.env, DISPLAY: ctx.display } }).toString();
  const out = path.dirname(ctx.mockLog);
  let shots = 0;
  const screen = (name) => x('scrot', '-o', path.join(out, `screen-${String(++shots).padStart(2, '0')}-${name}.png`));
  const tools = () => fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l)).filter((r) => r.kind === 'tool-result');
  const turn = async (calls, during) => {
    const t = ctx.log.mark(), had = tools().length;
    await sendPrompt(ctx, `WITNESS_CALLS ${JSON.stringify(calls.map((args) => ({ name: 'browser', args })))}`);
    if (during) await during(t);
    await untilLine(ctx, t, (r) => r.msg === 'unit.end' && r.unit_kind === 'message.turn', 90000);
    await sleep(500);
    const seen = new Set();
    return { t, answers: tools().slice(had).filter((r) => /browser/.test(r.for) && !seen.has(r.for) && seen.add(r.for)).map((r) => r.content) };
  };
  const rows = [], add = (r) => { rows.push(r); console.log(JSON.stringify(r)); };

  await turn([{ action: 'navigate', url: `${at}/wanted` }, { action: 'new_tab', url: `${at}/other` }]);
  x('xdotool', 'mousemove', '507', '156', 'click', '1'); // the Browser stage in the app's own window
  await sleep(3000);
  screen('browser-stage');
  const windows = x('xdotool', 'search', '--onlyvisible', '--name', '.*').trim().split('\n');
  const sized = windows.map((w) => { try { return [w, x('xdotool', 'getwindowgeometry', '--shell', w).match(/WIDTH=(\d+)\nHEIGHT=(\d+)/).slice(1).map(Number)]; } catch { return [w, [0, 0]]; } });
  const main = sized.sort((a, b) => b[1][0] * b[1][1] - a[1][0] * a[1][1]).find((w) => w[1][0] < 1440)?.[0] ?? sized[0][0];
  console.log(`windows=${JSON.stringify(sized)} main=${main}`);
  await ctx.page.getByRole('tab', { name: 'Browser', exact: true }).first().click();
  await sleep(1500);
  await ctx.shot('remote-browser-stage');
  const person = ctx.page.context().browser();
  const second = await person.newPage({ viewport: { width: 1440, height: 900 } });
  await second.goto(ctx.page.url());
  await second.getByRole('tab', { name: 'Browser', exact: true }).first().click();
  await second.getByRole('tablist', { name: 'Browser tabs' }).waitFor({ timeout: 20000 });
  const press = (name) => second.getByRole('tablist', { name: 'Browser tabs' }).getByRole('tab', { name: new RegExp(name) }).first().click({ timeout: 5000 });
  let wide = true;
  const resize = () => { wide = !wide; x('xdotool', 'windowsize', main, wide ? '1024' : '860', wide ? '768' : '640'); };

  const nodes = (t) => ctx.log.after(t).filter((r) => r.msg === 'browser accessibility tree observed' || r.source_nodes !== undefined).map((r) => r.source_nodes);
  const refusals = (t) => ctx.log.after(t).filter((r) => /refused|read failed/.test(r.msg || '') && /browser|cef/.test(r.msg)).map((r) => `${r.msg}: ${r.cause ?? r.read_error_code ?? ''}`);
  const judge = (label, got) => got.answers.forEach((text, i) => add({ label, i, wanted: text.includes('WANTED'), other: text.includes('OTHER'), refused: /page read failed|ax_unavailable|ERR-/.test(text) ? text.slice(0, 400) : '', chars: text.length, nodes: nodes(got.t).join(','), refusals: refusals(got.t).slice(0, 3) }));

  const ACTIONS = { tree: { action: 'read_accessibility_tree' }, text: { action: 'read_page', format: 'text' }, audit: { action: 'audit_accessibility' } };
  const begun = { tree: (r) => r.msg === 'cef.ax.reserved', audit: (r) => r.msg === 'browser axe audit started', text: (r) => /cef\.read\.(reserved|dispatched)|browser native read/.test(r.msg || '') };
  await press('WANTED'); await sleep(1200);
  judge('tree undisturbed', await turn([ACTIONS.tree]));
  for (const [kind, call] of Object.entries(ACTIONS)) {
    await press('WANTED'); await sleep(1200);
    const did = [];
    const got = await turn([call], async (t) => {
      const end = Date.now() + 20000;
      while (Date.now() < end && !ctx.log.after(t).some(begun[kind])) await sleep(20);
      const act = async (what, fn) => { await fn(); did.push(`${what} ${new Date().toISOString().slice(17, 23)}`); };
      await sleep(300);
      await act('switched', () => press('OTHER'));
      screen(`${kind}-switched-away`);
      await sleep(500);
      await act('back', () => press('WANTED'));
      await act('resized', resize);
      screen(`${kind}-back-and-resized`);
    });
    const ended = ctx.log.after(got.t).find((r) => r.msg === 'browser action completed' || r.source_nodes !== undefined || r.msg === 'browser axe audit observed');
    did.push(`read ended ${(ended?.time ?? '').slice(17, 23)}`);
    console.log(`${kind}: ${did.join(', ')}`);
    judge(kind, got);
    fs.writeFileSync(path.join(out, `answer-${kind}.txt`), got.answers.join('\n----\n'));
    await ctx.shot(`${kind}-answered`);
  }
  // The picture: the person switches away as the agent takes it, so the tab is hidden for (part of) the capture.
  await press('WANTED'); await sleep(1200);
  const pic = await turn([{ action: 'screenshot' }], async (t) => {
    const end = Date.now() + 20000;
    while (Date.now() < end && !ctx.log.after(t).some((r) => /cef\.capture|browser capture|browser action|screenshot/.test(`${r.msg} ${r.action ?? ''}`))) await sleep(10);
    await press('OTHER');
  });
  const lines = ctx.log.after(pic.t);
  const done = lines.find((r) => r.msg === 'browser action completed' && r.action === 'screenshot');
  const hidden = lines.some((r) => r.msg === 'cef.capture.hidden');
  let pixel = [];
  if (done?.uri) {
    const digest = done.uri.split('/').pop();
    const file = path.join(ctx.dataRoot, 'objects', 'sha256', digest.slice(0, 2), digest.slice(2, 4), digest);
    fs.copyFileSync(file, path.join(out, 'agent-picture.jpg'));
    pixel = await ctx.page.evaluate(async (data) => {
      const image = await createImageBitmap(await (await fetch(`data:image/jpeg;base64,${data}`)).blob());
      const canvas = new OffscreenCanvas(image.width, image.height).getContext('2d');
      canvas.drawImage(image, 0, 0);
      return [...canvas.getImageData(image.width * 0.9, image.height * 0.5, 1, 1).data].slice(0, 3);
    }, fs.readFileSync(file).toString('base64'));
  }
  const pictureRight = pixel.length === 3 && [255, 0, 200].every((v, i) => Math.abs(v - pixel[i]) <= 12);
  console.log(`picture: pixel=${pixel} right=${pictureRight} hidden_during_capture=${hidden} answer=${(pic.answers[0] ?? '').slice(0, 300)}`);
  fs.writeFileSync(path.join(out, 'answer-screenshot.txt'), pic.answers.join('\n----\n'));
  screen('end');
  await second.screenshot({ path: path.join(out, 'person-view.png') });
  fs.writeFileSync(path.join(out, 'answers.json'), JSON.stringify(rows, null, 1));
  server.close();
  const whole = rows.find((r) => r.label === 'tree undisturbed').nodes;
  const bad = rows.filter((r) => !r.wanted || r.other || r.refused || (r.label === 'tree' && r.nodes !== whole));
  report(ctx, 'read-while-switching', ctx.log.mark(), { reads: rows.length, not_the_page: bad.map((r) => r.label).join('; ') || 'none' }, { 'every read gave the whole page the agent asked for': bad.length === 0, 'the picture is of the tab the agent was on': pictureRight });
}