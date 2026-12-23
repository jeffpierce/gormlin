// Run under WSL: node tools/witness/mcp-results.mjs /absolute/package/Gormlin
// What a model is sent for an MCP result, restarting a server in one message, and the fs refusals. The server is
// added in Admin, a scripted local model makes the calls, and the checks read the requests that model received,
// the server's own journal and the files on disk.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { freePort, sleep, startXvfb, startApp } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';
import { admin, connectModel, fullTier } from './local-model.mjs';
import { fixtures } from './mcp-results-fixtures.mjs';

const pkg = process.argv[2];
if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'mcp-witness-'));
const dataRoot = path.join(base, 'witness-data');
const project = path.join(base, 'project');
const evidence = path.join(base, 'evidence');
const journalFile = path.join(evidence, 'mcp-server.jsonl');
for (const dir of [dataRoot, path.join(project, 'notes-dir'), evidence]) fs.mkdirSync(dir, { recursive: true });
fs.writeFileSync(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));
fs.writeFileSync(journalFile, '');
const sub = path.join(project, 'notes-dir');
const same = path.join(sub, 'same.txt');
fs.writeFileSync(same, 'needle keep me\n');
fs.utimesSync(same, 1700000000, 1700000000);
// The host starts the server from its own folder of plain files, as a user's server would be.
const serverDir = path.join(base, 'server');
fs.mkdirSync(serverDir);
for (const f of ['mcp-results-server.mjs', 'mcp-results-fixtures.mjs']) fs.copyFileSync(path.join(path.dirname(fileURLToPath(import.meta.url)), f), path.join(serverDir, f));

const results = [];
const check = (name, ok, seen) => {
  results.push({ name, ok: Boolean(ok), seen });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(seen)?.slice(0, 900)));
};
const note = (name, seen) => { results.push({ name, ok: true, note: true, seen }); console.log('NOTE ' + name + ': ' + JSON.stringify(seen)); };
const count = (text, part) => text.split(part).length - 1;

const remote = (tool, args = {}) => ({ tool: 'mcp', args: { action: 'call', server: 'witness', tool, arguments: args } });
const file = (args) => ({ tool: 'fs', args });
const pointer = /artifact \{uri:"([^"]+)", media_type:"([^"]*)", size:(\d+), sha256:"([^"]+)"\}/;
const readFrom = (first, offset) => {
  const m = pointer.exec(first);
  return m && [{ tool: 'mcp', args: { action: 'read_result', artifact: { uri: m[1], media_type: m[2], size: Number(m[3]), sha256: m[4] }, offset_bytes: offset, max_bytes: 65536 } }];
};
// Each lane says what the model does next, from the results it has so far in this turn.
const steps = (...list) => (got) => list[got.length] && [list[got.length]];
const lanes = {
  short: steps(remote('short')),
  structured: steps(remote('structured')),
  meta: steps(remote('meta')),
  image: steps(remote('image')),
  failing: steps(remote('failing')),
  seed: steps(remote('seeded', { seed: '2' }), remote('seeded', { seed: 2 })),
  large: (got) => {
    if (!got.length) return [remote('large')];
    if (got.length === 1) return readFrom(got[0].text, 0);
    const page = JSON.parse(got.at(-1).text);
    return page.complete || got.length > 12 ? undefined : readFrom(got[0].text, page.next_offset);
  },
  share: steps({ tool: 'mcp', args: { action: 'update', server_name: 'witness', server_config: { shared: true } } }),
  restart: (got) => !got.length
    ? ['disable', 'enable'].map(action => ({ tool: 'mcp', args: { action, server_name: 'witness' } }))
    : got.length === 2 ? [remote('short')] : undefined,
  fs: steps(file({ action: 'list', path: sub, pattern: '*.txt' }), file({ action: 'search', path: sub, pattern: 'needle' }),
    file({ action: 'list', directory: sub, pattern: '*.txt' }), file({ action: 'search', directory: sub, pattern: 'needle' }),
    file({ action: 'edit', path: same, edits: [{ search: 'keep me', replace: 'keep me' }] })),
};

const plain = (content) => typeof content === 'string' ? content : (content ?? []).map(p => p.text ?? '').join('');
const turns = new Map(); // "lane n" -> what the model held at that turn's last request
function answer({ prompt, messages }) {
  const m = /WMCP ([a-z]+) (\d+)/.exec(prompt);
  if (!m) return undefined;
  const names = new Map(messages.flatMap(x => x.tool_calls ?? []).map(c => [c.id, c.function.name]));
  const got = messages.filter(x => x.role === 'tool' && names.get(x.tool_call_id) !== 'tool_search').map(x => ({ text: plain(x.content), raw: x }));
  const images = messages.flatMap(x => Array.isArray(x.content) ? x.content : []).filter(p => p.type === 'image_url').map(p => p.image_url.url);
  const calls = lanes[m[1]](got);
  turns.set(m[1] + ' ' + m[2], { got, images, messages, done: !calls });
  return { lane: m[1], calls, text: 'finished ' + m[1] + ' ' + m[2] };
}

const journal = () => fs.readFileSync(journalFile, 'utf8').trim().split('\n').filter(Boolean).map(l => JSON.parse(l));
const alive = () => [...new Set(journal().filter(r => r.event === 'start').map(r => r.pid))].filter(pid => {
  try { return fs.readFileSync('/proc/' + pid + '/cmdline', 'utf8').includes('mcp-results-server.mjs'); } catch { return false; }
});

let xvfb, mock, app, browser;
try {
  const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
  xvfb = await startXvfb();
  mock = await startProbeMock(new Map(), path.join(evidence, 'mock-model.jsonl'), { answer, model: { context_length: 1000000, architecture: { input_modalities: ['text', 'image'] }, supported_parameters: ['tools'] } });
  const port = await freePort();
  app = await startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: evidence, extraArgs: ['--log-level=info'] });
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(15000);
  await page.goto('http://127.0.0.1:' + port + '/');
  const shot = (name, where = page) => where.screenshot({ path: path.join(evidence, name + '.png') });
  const ctx = { page, shot, log: app.log };
  try {
    await connectModel(page, mock.port, 'openrouter');
    await admin(page, 'Integrations');
    await page.getByRole('button', { name: 'Add server', exact: true }).click();
    const row = page.locator('.mcpServers__row').last();
    await row.getByLabel('Stable name').fill('witness');
    await row.getByLabel('Command', { exact: true }).fill(process.execPath);
    await row.getByLabel(/^Arguments/).fill(path.join(serverDir, 'mcp-results-server.mjs') + '\n' + journalFile);
    await row.getByLabel('Saved configuration enabled').check();
    await row.getByRole('button', { name: 'Save server' }).click();
    const saved = page.locator('.mcpServers__row', { hasText: 'witness' });
    await saved.getByText(/^Connected · 7 tools$/).waitFor({ timeout: 30000 });
    await saved.scrollIntoViewIfNeeded();
    await shot('server-added');
    check('Admin adds the server and shows it connected with 7 tools', true, 'server-added.png');

    let serial = 0;
    const turn = async (lane, wait = 60000) => {
      const key = lane + ' ' + ++serial;
      await sendPrompt(ctx, 'WMCP ' + key);
      await page.getByText('finished ' + key, { exact: true }).waitFor({ timeout: wait });
      const t = turns.get(key);
      fs.writeFileSync(path.join(evidence, 'turn-' + key.replace(' ', '-') + '.json'), JSON.stringify(t.messages, null, 1));
      return t;
    };
    await page.getByRole('tab', { name: 'Chat', exact: true }).click();
    await sendPrompt(ctx, 'setup chat');
    await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
    await fullTier(page);

    // One frame: its header once, its begin and end once, and the body between them.
    const framed = (text, body) => {
      const m = /SECURITY FRAME source=[^\n]*\n[^]*?BEGIN UNTRUSTED CONTENT \[frame=([^\]]+)\]([^]*?)END UNTRUSTED CONTENT \[frame=\1\]/.exec(text);
      return Boolean(m) && m[2].includes(body);
    };
    const frames = (text) => count(text, 'SECURITY FRAME');
    const noPointer = (text) => !/read_result|Original result|original_result|Tool metadata/.test(text);

    let t = (await turn('short')).got[0].text;
    note('1 short: characters the model received for 600 from the server', { text: t.length, serialized: JSON.stringify(t).length });
    check('1 short: the server text is there once, inside its frame', count(t, fixtures.short) === 1 && framed(t, fixtures.short), t);
    check('1 short: one frame, no read pointer, no metadata line', frames(t) === 1 && noPointer(t), t);

    await openOriginal('short', 'mcp-full-short');

    const large = (await turn('large', 180000)).got;
    t = large[0].text;
    note('2 large: the whole message', t.length < 3000 ? t : t.slice(0, 500) + '...' + t.length);
    check('2 large: the model is told once that the text was not included, and gets one pointer',
      count(t, 'Text result stored as an attachment.') === 1 && count(t, 'was not attached') === 1 && count(t, 'read_result') === 1 && !t.includes('large-000000'), t.slice(0, 1500));
    const pages = large.slice(1).map(r => JSON.parse(r.text));
    const whole = pages.map(p => /BEGIN UNTRUSTED CONTENT \[frame=([^\]]+)\]\n([^]*)\nEND UNTRUSTED CONTENT \[frame=\1\]/.exec(p.text)[2]).join('');
    check('2 large: following the pointer returns the server text whole', JSON.parse(whole).content[0].text === fixtures.large && pages.at(-1).complete === true,
      { pages: pages.length, bytes: whole.length });

    await openOriginal('large', 'mcp-full-large');

    t = (await turn('structured')).got[0].text;
    note('3 structured: characters', t.length);
    check('3 structured: the JSON is there once, inside one frame', count(t, 'STRUCTURED-VALUE') === 1 && frames(t) === 1 && framed(t, 'STRUCTURED-VALUE') && noPointer(t), t);

    t = (await turn('meta')).got[0].text;
    check('4 _meta: the reserved key is not sent', !t.includes('RESERVED-META') && !t.includes('io.modelcontextprotocol') && t.includes('META-BODY'), t);
    const metaPart = t.slice(t.indexOf('Remote metadata'));
    check('4 _meta: the other key is sent once, inside its frame', count(t, 'OPEN-META') === 1 && framed(metaPart, 'OPEN-META'), t);

    const image = await turn('image');
    check('5 image: the image reaches the model as an image, byte for byte', image.images.length === 1 && image.images[0] === 'data:image/png;base64,' + fixtures.png,
      { images: image.images.map(u => u.slice(0, 60) + ' ' + u.length), text: image.got[0].text });
    note('5 image: the text beside it', image.got[0].text);
    t = (await turn('failing')).got[0].text;
    check('5 error: the server text is there once and says it is an error', count(t, 'FAILING-TOOL-BODY') === 1 && count(t, 'Tool error (is_error: true)') === 1 && noPointer(t), t);

    const seed = (await turn('seed')).got;
    const hint = seed[0].text.split('\n').filter(l => l.includes('arguments.seed'));
    note('6 seed "2": the note', hint);
    check('6 seed "2": the server refuses it and one note names arguments.seed', seed[0].text.includes('seed must be an integer, got 2') && hint.length === 1, seed[0].text);
    check('6 seed "2": the note names the field and says numbers go without quotes', hint.length === 1 && /arguments\.seed as integer/.test(hint[0]) && /without quotes/.test(hint[0]), hint);
    const sent = journal().filter(r => r.tool === 'seeded').map(r => r.args);
    check('6 the server got "2" once and then 2, and 2 works', JSON.stringify(sent) === '[{"seed":"2"},{"seed":2}]' && seed[1].text.includes('SEED-OK 2') && !seed[1].text.includes('arguments.seed'), { sent, text: seed[1].text });

    const f = (await turn('fs')).got.map(r => r.text);
    check('9 fs list and fs search take path', f[0].includes('same.txt') && f[1].includes('needle keep me') && !/ERR-/.test(f[0] + f[1]), f.slice(0, 2));
    const shown = f.slice(2, 4).map(m => JSON.parse(m.slice(m.indexOf('{'))));
    check('9 with directory, each message says to use path and shows a call of the right form',
      f.slice(2, 4).every((m, i) => m.includes('does not accept directory; use path') && shown[i].action === ['list', 'search'][i] && shown[i].path && shown[i].pattern), f.slice(2, 4));
    note('9 the call shown carries the caller\'s own folder and pattern', { own: shown.every(c => sub.endsWith(c.path)), shown });
    const stat = fs.statSync(same);
    note('9 the message for the edit', f[4]);
    check('9 an edit that changes nothing is refused and the file keeps its bytes and time', /same|identical|nothing/i.test(f[4]) && !/"replacements"|"written":true/.test(f[4])
      && fs.readFileSync(same, 'utf8') === 'needle keep me\n' && stat.mtimeMs === 1700000000000, { text: f[4], mtime: stat.mtimeMs });

    // A server that is not shared (the default) has the host's own connection and one for this chat: two processes.
    await restarts(turn, 'own connection per chat', 2);
    t = (await turn('share')).got[0].text;
    await untilTrue(() => alive().length === 1, 10000, 'one process for the shared server');
    await restarts(turn, 'shared', 1);
    await shot('after-restarts');
    const batches = app.log.all().filter(r => r.msg === 'message: tool batch scheduled' && r.tools === 'mcp,mcp');
    check('8 the host ran each disable and enable in order, not side by side', batches.length === 20 && batches.every(r => r.decision === 'serial' && r.cause === 'mcp_disable_before_enable'),
      batches.map(r => r.decision + ' ' + r.cause));
    note('8 server starts over the whole run', journal().filter(r => r.event === 'start').length);
  } catch (err) {
    await shot('failure').catch(() => {});
    throw err;
  }

  async function restarts(turn, kind, processes) {
    for (let i = 1; i <= 10; i++) {
      const before = alive();
      const mark = journal().length;
      const got = (await turn('restart')).got.map(r => r.text);
      const after = alive();
      await sleep(1000);
      const later = alive();
      const answered = journal().slice(mark).filter(r => r.event === 'call').map(r => r.pid);
      check('8 ' + kind + ', restart ' + i + ': every old process is gone, ' + processes + ' run, and one new process answers the call',
        before.length === processes && after.length === processes && JSON.stringify(later) === JSON.stringify(after) && !after.some(p => before.includes(p))
          && answered.length === 1 && after.includes(answered[0]) && count(got[2] ?? '', fixtures.short) === 1,
        { before, after, later, answered, got: got.map(x => x.slice(0, 200)) });
    }
  }

  // The operator's way to the whole result: open the call's row, then Technical details, then the exact original.
  async function openOriginal(tool, name) {
    const group = page.locator('.toolCallRowGroup', { hasText: 'Called MCP tool ' + tool + ' on witness' }).last();
    await group.locator('button[aria-expanded]').first().click();
    await group.getByText('Technical details').click();
    const link = group.getByRole('link', { name: 'Download complete original MCP result' });
    const [download] = await Promise.all([page.waitForEvent('download'), link.click()]);
    const file = path.join(evidence, name + '-download.json');
    await download.saveAs(file);
    const body = fs.readFileSync(file);
    check('7 ' + tool + ': the operator downloads the server result whole', JSON.parse(body).content[0].text === fixtures[tool],
      { bytes: body.length, sha256: crypto.createHash('sha256').update(body).digest('hex') });
    await group.getByText('View exact original JSON').click();
    await sleep(1500);
    await group.getByText('View exact original JSON').scrollIntoViewIfNeeded();
    await shot(name);
    const shown = await group.innerText();
    if (tool === 'short') check('7 short: the chat shows the exact original, checked against its digest', shown.includes('Verified original JSON text') && count(shown, fixtures.short) >= 1, shown.slice(-900));
    else note('7 large: what the chat says instead of the preview', shown.slice(-400));
  }
} finally {
  await browser?.close().catch(() => {});
  await app?.stop();
  mock?.close();
  xvfb?.stop();
  if (app) fs.copyFileSync(app.log.file, path.join(evidence, 'gormlin.log.jsonl'));
  await sleep(500);
  if (app) check('no server process is left after the app closed', alive().length === 0, alive());
  fs.writeFileSync(path.join(evidence, 'results.json'), JSON.stringify(results, null, 1));
  const checks = results.filter(r => !r.note);
  console.log(checks.filter(r => r.ok).length + ' of ' + checks.length + ' checks passed; evidence=' + evidence);
}
if (results.some(r => !r.ok)) process.exitCode = 1;
