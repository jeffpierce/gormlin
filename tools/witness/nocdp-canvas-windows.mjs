#!/usr/bin/env node
// Page canvas witness against a Windows build (run inside WSL; mirrored networking
// shares 127.0.0.1 with Windows). The Windows app is started separately with a
// scratch --data-root, --remote-listen 127.0.0.1:<port>, --autorun-stage browser and
// --no-activation-registration. This script starts the mock model and the fixture
// pages in WSL, drives the app's remote view with headless Playwright, runs the
// cases in WITNESS_CANVAS_CASES (default c1,c3) and samples the app's own window
// with nocdp-canvas-winsampler.ps1 (PrintWindow on that window only).
//
//   node tools/witness/nocdp-canvas-windows.mjs --port <app port> --pid <gormlin.exe pid>
//        --data-root /mnt/c/.../witness-scratch-data --out /mnt/c/.../out/witness-win-run
import fs from 'node:fs';
import path from 'node:path';
import { spawn, execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { HostLog, sleep } from './lib.mjs';
import { startMockModel } from './mock-model.mjs';
import { noCdpCanvas } from './nocdp-canvas.mjs';

const arg = name => { const i = process.argv.indexOf('--' + name); return i < 0 ? undefined : process.argv[i + 1]; };
const port = Number(arg('port'));
const pid = Number(arg('pid'));
const dataRoot = arg('data-root');
const out = arg('out');
if (!port || !pid || !dataRoot || !out || !/witness/i.test(path.basename(dataRoot))) {
  throw new Error('need --port, --pid, --out and a --data-root whose name contains "witness"');
}
fs.mkdirSync(out, { recursive: true });
const win = p => execFileSync('wslpath', ['-w', p], { encoding: 'utf8' }).trim();
const here = name => fileURLToPath(new URL(name, import.meta.url));
// Fractions of the client area; the page area is right of the trail and below the toolbar.
const POINTS = [['pane_a', 0.88, 0.91], ['pane_b', 0.6, 0.83], ['marker', 0.37, 0.43]];

const tools = process.env.WITNESS_TOOLS || '/home/jeff/gormlin-witness-tools';
const { chromium } = createRequire(tools + '/')('playwright-core');
const mock = await startMockModel({ logPath: path.join(out, 'mock-model.jsonl') });
const browser = await chromium.launch();
let failed = false;
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  let n = 0;
  const shot = async label => { await page.screenshot({ path: path.join(out, String(++n).padStart(2, '0') + '-' + label + '.png') }); };
  const startNative = async dir => {
    const child = spawn('pwsh.exe', ['-NoProfile', '-File', win(here('./nocdp-canvas-winsampler.ps1')), '-ProcessId', String(pid),
      '-OutDir', win(dir), '-LogPath', win(path.join(dataRoot, 'logs', 'gormlin.log.jsonl')),
      '-MarksPath', win(path.join(dir, 'marks.jsonl')), '-PointsJson', JSON.stringify(POINTS)], { stdio: ['ignore', 'inherit', 'inherit'] });
    let exited = false;
    child.once('exit', () => { exited = true; });
    return {
      async stopNative() {
        fs.writeFileSync(path.join(dir, 'sampler.stop'), '');
        for (let i = 0; i < 100 && !exited; i++) await sleep(100);
        if (!exited) child.kill();
      },
    };
  };
  const ctx = { page, display: null, log: new HostLog(dataRoot), shot, results: [], mock, dataRoot,
    mockLog: path.join(out, 'mock-model.jsonl'), startNative };
  await page.goto('http://127.0.0.1:' + port + '/');
  await page.getByLabel('Message', { exact: true }).or(page.getByText('Set up your provider')).first().waitFor({ timeout: 60000 });
  await sleep(3000);
  if (await page.getByText('Set up your provider').isVisible()) {
    await page.locator('select').first().selectOption('compat:custom');
    await page.getByPlaceholder('https://host.example/v1').fill('http://127.0.0.1:' + mock.port + '/v1');
    await page.locator('input[id$="-name"]').fill('Witness mock');
    await page.getByPlaceholder('API key').fill('witness-not-a-secret');
    await page.locator('input[type=radio][value=unpriced]').check();
    await page.getByRole('button', { name: 'Continue' }).click();
    await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
    await sleep(3000);
  }
  await page.getByRole('button', { name: /Message model/ }).click();
  await page.getByRole('button', { name: /witness-model/ }).first().click();
  await sleep(800);
  await shot('model-chosen');
  process.env.WITNESS_CANVAS_CASES ||= 'c1,c3';
  await noCdpCanvas(ctx);
} catch (e) {
  failed = true;
  console.log('windows witness FAILED: ' + e.message);
} finally {
  await browser.close();
  mock.server.close();
  try {
    execFileSync('python3', [here('./nocdp-canvas-report.py'), out], { stdio: ['ignore', 'ignore', 'inherit'] });
  } catch (e) { console.log('canvas report failed: ' + e.message); }
}
process.exit(failed ? 1 : 0);
