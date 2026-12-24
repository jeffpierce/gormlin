// Run under WSL: node tools/witness/webmcp.mjs /absolute/package/Gormlin [1,2,3,4,5,6]
// Site tools (WebMCP) in the running app: a page served here registers a tool, a scripted local model lists and calls
// it, and the harness answers 'Allow this site tool to run?'. Whether the page ran its tool is read from the page's own
// request to this script; for the local file: page of part 6, from the page's own text.
// 1 Allow once, 2 Always allow, 3 Forget and Deny, 4 the question waits and Stop closes it, 5 a Jobs worker, 6 folder rules.
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { freePort, startXvfb, startApp, sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';
import { siteToolParts } from './webmcp-steps.mjs';

const pkg = process.argv[2];
const parts = (process.argv[3] ?? '1,2,3,4,5,6').split(',');
if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');
// As in browser-batch.mjs: Xvfb's socket goes into a private /tmp/.X11-unix.
if (!process.env.WITNESS_OWN_X11) {
  const again = spawnSync('unshare', ['--user', '--mount', '--map-current-user', '--keep-caps', 'sh', '-c', 'mount -t tmpfs none /tmp/.X11-unix && exec "$@"', 'sh',
    process.execPath, ...process.argv.slice(1)], { stdio: 'inherit', env: { ...process.env, WITNESS_OWN_X11: '1' } });
  process.exit(again.status ?? 1);
}

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'webmcp-witness-'));
const dataRoot = path.join(base, 'witness-data');
const project = path.join(base, 'project');
const evidence = path.join(base, 'evidence');
const ruled = path.join(project, 'other-folder'); // where part 6 puts its rule; the local page lies elsewhere
const localPage = path.join(project, 'page-folder', 'local-tool-page.html');
for (const dir of [dataRoot, evidence, ruled, path.dirname(localPage)]) fs.mkdirSync(dir, { recursive: true });
fs.writeFileSync(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));

const TOOL = 'add_note';
const VALUE = 'PAGEVALUE-8812';
// The tool adds a line the page shows, counts it, and returns a value only the page knows. tell: also report to this script.
const toolPage = (title, tell) => `<!doctype html><html><head><title>${title}</title></head><body><h1>${title}</h1><p id="runs">runs: 0</p><ul id="notes"></ul><script>
let runs = 0;
document.modelContext.registerTool({ name: '${TOOL}', title: 'Add a note', description: 'Adds a note to this page.',
  inputSchema: { type: 'object', properties: { note: { type: 'string' } }, required: ['note'] },
  async execute({ note }) {
    const li = document.createElement('li'); li.textContent = 'note ' + note; document.getElementById('notes').append(li);
    document.getElementById('runs').textContent = 'runs: ' + ++runs;
    ${tell ? "await fetch('/ran?note=' + encodeURIComponent(note));" : ''}
    return { runs, value: '${VALUE}' };
  } });
</script></body></html>`;
fs.writeFileSync(localPage, toolPage('Local tool page', false));
const git = (...args) => execFileSync('git', ['-C', project, '-c', 'user.name=Witness', '-c', 'user.email=witness@example.invalid', ...args]);
git('init', '-q');
git('add', 'page-folder');
git('commit', '-qm', 'Witness project');

const results = [];
const check = (name, ok, seen) => {
  results.push({ name, state: ok ? 'PASS' : 'FAIL', seen });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + ' | seen: ' + JSON.stringify(seen).slice(0, ok ? 420 : 1500));
};
const note = (name, seen) => { results.push({ name, state: 'NOTE', seen }); console.log('NOTE ' + name + ' | seen: ' + JSON.stringify(seen).slice(0, 700)); };
const settings = () => JSON.parse(fs.readFileSync(path.join(dataRoot, 'settings.json'), 'utf8'));
const rules = () => settings().config?.Security?.permissions ?? [];
const grant = (origin) => settings().webmcpPermissions?.[origin]?.tools?.[TOOL]?.decision ?? null;

// Lanes: one prompt each, its calls sent one after the other's answer; answers holds what the host said to each.
const probes = new Map();
const answers = new Map();
const finished = new Set();
const browserCall = (action, args = {}) => ({ tool: 'browser', args: { action, ...args } });
const list = browserCall('webmcp_list');
const call = (text) => browserCall('webmcp_call', { tool: TOOL, input: { note: text } });
const until = (step, re, max = 12) => ({ step, re, max }); // repeat the call until its answer matches
// On Linux the browser now and then rejects a navigation before it starts (native_input_owner_unavailable) and says to retry.
const go = (url) => until(browserCall('navigate', { url }), /^(?![^]*"outcome":"rejected")/, 4);
function lane(name, ...items) {
  probes.set(name, { next: async (said) => {
    answers.set(name, said);
    let i = 0;
    for (const item of items) {
      const { step, re, max } = item.tool ? { step: item, re: /^/, max: 1 } : item;
      let tries = 0, done = false;
      while (i < said.length && !done) done = re.test(said[i++].text) || ++tries >= max;
      if (done) continue;
      if (tries) await sleep(300);
      return [step];
    }
    finished.add(name);
  } });
}
// The last answer to one action of a lane, whole; none reads as a plain sentence, never as a refusal.
const said = (name, action) => answers.get(name)?.filter(a => a.args.action === action).at(-1)?.text ?? 'no answer to ' + action;
const short = (text) => text.replace(/^SECURITY FRAME[^]*?BEGIN UNTRUSTED CONTENT \[[^\]]*\]\s*/, '').replace(/\s+/g, ' ').slice(0, 330);

let xvfb, mock, app, browser, site;
try {
  const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
  xvfb = await startXvfb();
  site = await startSite();
  mock = await startProbeMock(probes, path.join(evidence, 'mock-model.jsonl'));
  const port = await freePort();
  app = await startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: evidence, extraArgs: ['--log-level=info'] });
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(15000);
  await page.goto('http://127.0.0.1:' + port + '/');
  const shot = (name) => page.screenshot({ path: path.join(evidence, name + '.png') });
  const native = (...command) => execFileSync(command[0], command.slice(1), { env: { ...process.env, DISPLAY: xvfb.display } });
  const screen = (name) => native('scrot', '-o', path.join(evidence, name + '-screen.png'));
  // Presses a tab in the app's own window (1024 by 768, centred on the 1440 by 900 display).
  const show = async (tab) => { native('xdotool', 'mousemove', { Chat: '257', Browser: '507' }[tab], '156', 'click', '1'); await sleep(2500); };
  const dialog = page.getByRole('dialog', { name: 'Allow this site tool to run?' });
  const card = page.locator('.askUserDialog');
  const shown = (what) => page.evaluate((w) => window.witnessShown[w].size, what); // every question the page ever showed
  let sent;
  const start = async (name) => { sent = app.log.mark(); await sendPrompt({ page }, 'R3 P1 ' + name); };
  const turnEnded = () => app.log.after(sent).some(r => r.msg === 'unit.end' && r.unit_kind === 'message.turn');
  const replied = (name) => untilTrue(() => finished.has(name) && turnEnded(), 60000, name + ' to end');
  const logged = (re, from = sent) => app.log.after(from).filter(r => re.test(r.msg ?? ''));
  const decided = () => logged(/^webmcp\.consent\.decided$/).map(({ decision, source, cause, grant_written, wait_ms }) => ({ decision, source, cause, grant_written, wait_ms }));
  // Sends a lane and waits for its question; then answers it and waits for the turn's end.
  const asked = async (name) => { await start(name); await dialog.waitFor({ timeout: 30000 }); await shot(name + '-question'); return dialog.innerText(); };
  const answer = async (name, label) => { await dialog.getByRole('button', { name: label }).click(); await dialog.waitFor({ state: 'detached' }); await replied(name); await shot(name); };
  const quiet = async (name) => { const before = await shown('consent'); await start(name); await replied(name); await shot(name); return await shown('consent') === before; };
  // Forget in the Browser's own Site tools list. The remote view has no Browser tab, so this is pressed in the app's window:
  // the Site tools button by its place, then Tab past Close to the one Forget button.
  const forget = async () => {
    const mark = app.log.mark();
    await show('Browser');
    native('xdotool', 'mousemove', '1090', '244', 'click', '1');
    await sleep(1500);
    screen('site-tools');
    native('xdotool', 'key', '--delay', '200', 'Tab', 'Tab', 'Return');
    await untilTrue(() => logged(/^webmcp\.grant\.forgotten$/, mark).length === 1, 10000, 'Forget in Site tools');
    await sleep(700);
    screen('site-tools-forgot');
    native('xdotool', 'key', 'Escape');
  };
  const ordinary = site.origin + '/tool';

  const all = siteToolParts({ site, page, app, dialog, ruled, localPage, TOOL, VALUE, check, note, lane, list, call, until, go, browserCall, said, short, answers, grant,
    shot, screen, show, shown, start, replied, turnEnded, logged, decided, asked, answer, quiet, forget, setRule, ordinary, sentAt: () => sent });
  await connect(page, shot);
  await sendPrompt({ page }, 'R3 setup chat');
  await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
  await page.getByRole('button', { name: /^Permission tier:/ }).click();
  await page.getByRole('option', { name: /^Full/ }).click();
  await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor();
  await page.evaluate(() => {
    const kinds = { consent: '.webmcpConsent', card: '.askUserDialog' };
    window.witnessShown = { consent: new Set(), card: new Set() };
    new MutationObserver(list => {
      for (const added of list.flatMap(m => [...m.addedNodes])) if (added instanceof Element) for (const [kind, css] of Object.entries(kinds))
        for (const el of [added, ...added.querySelectorAll(css)]) if (el.matches(css)) window.witnessShown[kind].add(el);
    }).observe(document.body, { childList: true, subtree: true });
  });
  // Every part but the first starts with the served page in the Browser and nothing remembered.
  lane('open', go(ordinary), until(list, new RegExp(TOOL)));
  await start('open');
  await replied('open');
  await show('Browser');
  for (const part of parts) {
    try { await all[part](); } catch (err) {
      await shot('failure-' + part).catch(() => {});
      screen('failure-' + part);
      check(part + ' ended early', false, { error: err.message, answers: answers.size });
      if (await dialog.isVisible() || await card.isVisible()) break; // an open question would hold every later part
    }
  }

  const rejected = [...answers].flatMap(([name, all]) => all.filter(a => a.args.action === 'navigate' && a.text.includes('"outcome":"rejected"')).map(a => [name, /"error_code":"\w+"/.exec(a.text)?.[0]]));
  if (rejected.length) note('navigations the browser rejected, sent again', rejected);

  // One fs.read rule in Admin; level null removes it.
  async function setRule(scope, level) {
    await page.getByRole('tab', { name: 'Admin', exact: true }).click();
    await page.getByText('Tools & Sandbox', { exact: true }).first().click();
    await page.getByRole('heading', { name: 'Permission rules' }).waitFor();
    if (level) {
      const form = page.getByRole('group', { name: 'Add a rule' });
      await form.getByLabel('Subject').fill('fs.read');
      await form.getByLabel('Scope').fill(scope);
      await form.getByLabel('Level').selectOption(level);
      await page.getByRole('button', { name: 'Add rule', exact: true }).click();
    } else await page.locator('.securityPanel__table').first().getByRole('row').filter({ has: page.getByText(scope, { exact: true }) }).getByRole('button', { name: 'Remove' }).click();
    await page.getByRole('button', { name: 'Save security settings', exact: true }).click();
    await untilTrue(() => (rules().find(r => r.scope === scope)?.level ?? null) === level, 15000, 'the rule saved');
    await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  }
} finally {
  await browser?.close().catch(() => {});
  mock?.close();
  site?.close();
  await app?.stop();
  xvfb?.stop();
  if (app) fs.copyFileSync(app.log.file, path.join(evidence, 'gormlin.log.jsonl'));
  fs.writeFileSync(path.join(evidence, 'answers.json'), JSON.stringify(Object.fromEntries(answers), null, 1));
  fs.writeFileSync(path.join(evidence, 'results.json'), JSON.stringify(results, null, 1));
  const count = (state) => results.filter(r => r.state === state).length;
  console.log(`${count('PASS')} passed, ${count('FAIL')} failed; evidence=${evidence}`);
}
if (results.some(r => r.state === 'FAIL')) process.exitCode = 1;

// The served page, and the notes its tool reported in order.
async function startSite() {
  const served = { ran: [] };
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, 'http://x');
    if (url.pathname === '/tool') { res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' }); return res.end(toolPage('Site tool page', true)); }
    if (url.pathname === '/ran') served.ran.push(url.searchParams.get('note'));
    res.writeHead(204);
    res.end();
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  return Object.assign(served, { origin: 'http://127.0.0.1:' + server.address().port, close() { server.close(); server.closeAllConnections(); } });
}

async function connect(page, shot) {
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await page.getByRole('button', { name: 'Add an OpenAI-compatible host', exact: true }).click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  await form.getByLabel('Host', { exact: true }).selectOption('custom');
  await form.getByLabel('Base URL').fill('http://127.0.0.1:' + mock.port + '/v1');
  await form.getByLabel('Display name').fill('Site tools witness mock');
  await form.getByLabel('API key').fill('witness-not-a-secret');
  await form.locator('input[type=radio][value=operator]').check();
  await form.getByLabel('Input dollars per million tokens').fill('10');
  await form.getByLabel('Output dollars per million tokens').fill('20');
  await form.getByRole('button', { name: 'Connect', exact: true }).click();
  await form.getByText(/Connected\. 1 model found/).waitFor({ timeout: 30000 });
  await form.getByRole('button', { name: 'Done', exact: true }).click();
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  const picker = page.getByRole('button', { name: /Message model/ });
  const model = page.getByRole('button', { name: /witness-model/ }).first();
  await picker.click();
  if (!await model.isVisible()) { await page.reload(); await picker.click(); }
  await model.click({ timeout: 25000 });
  await shot('model-chosen');
}
