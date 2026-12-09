import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { brandingFixture } from './nocdp-branding.mjs';

const cdp = /dev[\s_-]?tools|(?:^|[^a-z])cdp(?:[^a-z]|$)|Accessibility\.getFullAXTree|Page\.(?:captureScreenshot|getFrameTree|createIsolatedWorld)|Runtime\.evaluate|Emulation\.setUserAgentOverride|Input\.dispatchMouseEvent/i;

function startFixtures(out) {
  const append = (name, row) => fs.appendFileSync(path.join(out, name + '.jsonl'),
    JSON.stringify({ time: new Date().toISOString(), ...row }) + '\n');
  const server = http.createServer((req, res) => {
    append('fixture', { url: req.url, userAgent: req.headers['user-agent'],
      hints: Object.fromEntries(Object.entries(req.headers).filter(([key]) => key.startsWith('sec-ch-ua'))) });
    if (brandingFixture(req, res, append)) return;
    const scheme = { '/ax': 'light', '/dark': 'dark', '/light': 'light', '/brand': 'light' }[req.url];
    if (!scheme) { res.writeHead(404); return res.end(); }
    res.writeHead(200, { 'Content-Type': 'text/html', 'Cache-Control': 'no-store',
      'Accept-CH': 'Sec-CH-UA-Full-Version-List, Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-UA-Platform-Version' });
    res.end('<!doctype html><meta charset=utf-8><title>Gormlin witness ' + req.url +
      '</title><style>:root{color-scheme:' + scheme + ';} body{font:24px sans-serif;margin:60px;}</style>' +
      '<main><h1>Witness page ' + req.url + '</h1><button aria-pressed=true>Pin witness</button>' +
      '<label><input type=checkbox checked> Enable witness</label><button disabled>Unavailable witness</button>' +
      '<p><a href="/light">Witness link</a></p></main>' +
      (req.url === '/brand' ? '<script src="/branding.js" defer></script>' : ''));
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve(server));
  });
}

function dump(out, label, records) {
  fs.writeFileSync(path.join(out, label + '.jsonl'), records.map(r => JSON.stringify(r)).join('\n') + '\n');
  for (const row of records) console.log(label, JSON.stringify(row));
}

async function committedSend(ctx, prompt) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, prompt);
  let commit;
  await untilTrue(() => {
    const rows = ctx.log.after(mark);
    commit = rows.find(r => r.msg === 'unit.end' && r.unit_kind === 'message.turn' &&
      r.outcome === 'completed' && r.effect_state === 'committed');
    return Boolean(commit);
  }, 42000, 'committed send: ' + prompt);
  return { mark, commit };
}

export async function noCdp(ctx) {
  const out = path.dirname(ctx.mockLog);
  const mode = process.env.WITNESS_NOCDP_MODE || 'all';
  const server = await startFixtures(out);
  const origin = 'http://127.0.0.1:' + server.address().port;
  let failed = false;
  const python = (name, ...args) => execFileSync('python3',
    [fileURLToPath(new URL('./nocdp-' + name + '.py', import.meta.url)), ...args], { timeout: 16000 });
  const captureNative = label => {
    const capture = path.join(out, 'native-' + label + '.xwd');
    execFileSync('xwd', ['-display', ctx.display, '-root', '-silent', '-out', capture], { timeout: 5000 });
    python('xwd', capture);
  };
  const openNativeBrowser = () => python('native-click', ctx.display, '310', '90');
  async function step(label, work) {
    const mark = ctx.log.mark();
    try {
      await work();
    } catch (e) {
      failed = true;
      console.log(label + ' attempt failed: ' + e.message);
    } finally {
      const records = ctx.log.after(mark).filter(r =>
        /^cef\.(?:capture|ax|page_canvas)|browser.*(?:failed|tool|action|extensions|UA-CH)/i.test(r.msg || '') ||
        (r.msg === 'unit.end' && ['tool.call', 'message.turn'].includes(r.unit_kind)) ||
        cdp.test(JSON.stringify(r)));
      dump(out, label + '-receipts', records);
      await ctx.shot(label);
    }
  }
  async function navigate(route) {
    await committedSend(ctx, 'WITNESS_NOCDP navigate ' + origin + route);
    await sleep(1800);
  }
  try {
    if (mode === 'ax') {
      await step('ax-open', () => navigate('/ax'));
      await step('ax-tree', () => committedSend(ctx, 'WITNESS_NOCDP read_accessibility_tree'));
      await step('ax-image', () => committedSend(ctx, 'WITNESS_NOCDP screenshot'));
    }
    if (mode === 'all' || mode === 'canvas') {
      for (const scheme of ['dark', 'light']) {
        await step('canvas-' + scheme, async () => {
          await navigate('/' + scheme);
          if (scheme === 'dark') {
            openNativeBrowser();
            await sleep(1200);
          }
          captureNative('canvas-' + scheme);
        });
      }
    }
    if (mode === 'all' || mode === 'branding') {
      await step('branding', async () => {
        if (mode === 'branding') {
          captureNative('branding-before');
          try {
            openNativeBrowser();
            await sleep(1200);
          } catch (error) {
            console.log('Could not open the native Browser pane:', error.message);
            console.log(execFileSync('xwininfo', ['-display', ctx.display, '-root', '-tree'], { encoding: 'utf8' }));
          }
        }
        await navigate('/brand');
        captureNative('branding');
        const file = path.join(out, 'branding-results.jsonl');
        await untilTrue(() => fs.existsSync(file) && fs.readFileSync(file, 'utf8').trim().split('\n').length === 4,
          12000, 'page and three worker UA-CH reports');
        console.log('branding', fs.readFileSync(file, 'utf8'));
      });
    }
    if (mode === 'all' || mode === 'extension') {
      await step('extension-remove', async () => {
        openNativeBrowser();
        await sleep(1400);
        python('native-click', ctx.display, '955', '178');
        await sleep(1800);
        captureNative('extensions-panel');
        const install = ctx.log.mark();
        python('native-click', ctx.display, '638', '298');
        await untilTrue(() => ctx.log.after(install).some(r => r.action === 'install' &&
          r.schema === 'gormlin.browser.extensions.v1'), 18000, 'extension install reply');
        await sleep(700);
        captureNative('extension-before-remove');
        const remove = ctx.log.mark();
        python('native-click', ctx.display, '693', '378');
        try {
          await untilTrue(() => ctx.log.after(remove).some(r =>
            r.action === 'remove' && (r.receipt || r.code)), 10000, 'extension Remove receipt');
        } finally {
          captureNative('extension-after-remove');
        }
      });
    }
    await step('sibling-chat', async () => {
      const { commit } = await committedSend(ctx, 'Witness sibling chat completion');
      await ctx.page.getByText('mock reply', { exact: true }).last().waitFor();
      console.log('sibling committed', JSON.stringify(commit));
    });
  } finally {
    await new Promise(resolve => {
      server.close(resolve);
      server.closeAllConnections();
    });
    const matches = ctx.log.all().filter(r => cdp.test(JSON.stringify(r)));
    dump(out, 'cdp-matches', matches);
    if (!matches.length) console.log('CDP receipt grep: no matches in ' + ctx.log.file);
  }
  if (failed) throw new Error('One or more witness steps did not finish. See the per-step receipts.');
}
