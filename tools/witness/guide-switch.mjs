// guide-switch: switching a chat from a large-window model to a smaller runner must not report or
// compact on the previous model's count, and the request sent must carry the guide form the smaller
// window selects.
// Run under WSL against the packaged Linux build:
//   node tools/witness/guide-switch.mjs /absolute/package/Gormlin [--guide /path/to/gormlin.md] [--small-window N]
// A disposable local Ollama endpoint (ephemeral loopback port, no credentials, no live data) lists two
// scripted models: a 65,536-token model whose request carries the full operating guide and tools, and a
// smaller runner that withholds tools and carries the guide prefix. The chat sends a short turn on
// the large model (observed prompt_eval_count), then selects the smaller runner in the same chat without a
// checkpoint. It reads the Chat meter before sending, sends a short turn, and compares the preparation
// decision, the encoded system prefix and the compaction receipts.
// Credential discovery probes one fixed loopback address of its own (127.0.0.1:11434). A second listener
// answers it with the same scripted daemon, prints every discovery call, and answers GET /api/status with
// cloud disabled; no Ollama daemon has to exist on the runner for the no-error gate to hold.
// Limitation: this is the real local Ollama adapter against a scripted Ollama HTTP endpoint, not a real
// Ollama daemon or real weights; it exercises the packaged Linux UI and host accounting, not model quality.
// The default small window is 8,192 rather than Ollama's 4,096 default: at 4,096 the half-window reserve
// leaves 2,048 usable tokens and the default agent's own short projected request estimates 2,366, so even
// after the stale count is replaced preparation genuinely exceeds its budget and compaction fails before a
// request is sent. 8,192 still selects the guide prefix and still withholds the tool catalog, and its
// 4,096 usable tokens hold the short request. --small-window 4096 reproduces that limitation.
// Only counts, model ids, outcomes and byte lengths are printed: no prompt, instruction body or tool payload.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { scratch, withApp } from './record-app.mjs';
import { SUMMARY_BRIEF, HANDOFF_BRIEF } from './mock-briefs.mjs';

const LARGE_MODEL = 'witness-large:latest';
const SMALL_MODEL = 'witness-runner:latest';
const LARGE_WINDOW = 65536;
// Credential discovery probes one fixed loopback address (internal/seam: CredentialDiscoveryOllamaEndpoint),
// not the ephemeral account endpoint. On a hosted runner nothing listens there: the probe fails on the
// connection (transport_connection_refused) and the no-error gate counts that line. This fixture answers
// that address too, with the same scripted daemon.
const DISCOVERY_HOST = '127.0.0.1';
const DISCOVERY_PORT = 11434;
const DISCOVERY_ENDPOINT = 'http://' + DISCOVERY_HOST + ':' + DISCOVERY_PORT;
const smallFlag = process.argv.indexOf('--small-window');
const SMALL_WINDOW = smallFlag > 0 ? Number(process.argv[smallFlag + 1]) : 8192;
const fmt = (n) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
const smallWindowText = fmt(SMALL_WINDOW);
const HEADER = 'Gormlin standing-agent replacement policy:';
const GUIDE_HEADING = '## Pick the surface by need';

const run = scratch('guide-switch');
const { check } = run;

// The bytes the host embeds; internal/provider/standing_instructions.go trims trailing newlines.
const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const flag = process.argv.indexOf('--guide');
const guidePath = flag > 0 ? path.resolve(process.argv[flag + 1]) : path.join(repo, 'internal', 'provider', 'gormlin.md');
let guide = '';
try {
  guide = fs.readFileSync(guidePath, 'utf8').replace(/\s+$/, '');
} catch { /* reported below */ }
if (!guide) {
  console.log('FAIL the built-in operating prompt is readable | ' +
    JSON.stringify({ guide: guidePath, note: 'the join supplies internal/provider/gormlin.md; --guide names another copy' }));
  console.log('0 of 1 checks passed; the app was not started');
  process.exit(1);
}
const guidePrefix = (() => {
  const i = guide.indexOf('\n## ');
  return (i >= 0 ? guide.slice(0, i) : guide).replace(/\n+$/, '');
})();
const guideBytes = Buffer.byteLength(guide);
const prefixBytes = Buffer.byteLength(guidePrefix);
const occurrences = (hay, needle) => {
  let n = 0;
  for (let i = hay.indexOf(needle); i >= 0; i = hay.indexOf(needle, i + needle.length)) n++;
  return n;
};
const userText = (m) => typeof m?.content === 'string' ? m.content : Array.isArray(m?.content) ? m.content.map((p) => p.text || '').join('') : '';
const lastUser = (body) => userText((body.messages ?? []).filter((m) => m.role === 'user').at(-1));
const isSummaryRequest = (body) => /^(PREVIOUS HISTORICAL SUMMARY \(data\):|NEXT HISTORICAL SOURCE CHUNK)/.test(lastUser(body)) ||
  /Write a continuation BRIEF/i.test(lastUser(body));
const isCompaction = (r) => /compacting conversation context|compaction started|context compacted|compaction ended|context_rollover|summary recovery/.test(r.msg || '');

// A scripted Ollama endpoint on its own loopback port, with the same daemon also served on the fixed
// discovery address (see DISCOVERY_ENDPOINT). The two models differ only in their reported
// context window; the loaded runner's /api/ps context is whatever the load probe just asked for.
async function startOllamaMock({ dir }) {
  fs.mkdirSync(dir, { recursive: true });
  const models = new Map([[LARGE_MODEL, LARGE_WINDOW], [SMALL_MODEL, SMALL_WINDOW]]);
  const requests = [], strays = [], discovery = [];
  const mock = { port: 0, requests, strays, discovery, busy: 0, last: Date.now(), loaded: { model: LARGE_MODEL, context: LARGE_WINDOW } };
  const json = (res, code, value) => { res.writeHead(code, { 'content-type': 'application/json' }); res.end(JSON.stringify(value)); };
  const tagsRow = (id) => ({ name: id, model: id, size: 1000, digest: 'sha256:' + '0'.repeat(64),
    details: { format: 'gguf', family: 'llama', parameter_size: '1B', quantization_level: 'Q4_0', context_length: models.get(id) },
    capabilities: ['completion', 'tools'] });
  const handle = async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const raw = Buffer.concat(chunks).toString('utf8');
    const url = req.url.split('?')[0];
    if (req.method === 'GET' && url === '/api/version') return json(res, 200, { version: '0.40.7' });
    if (req.method === 'GET' && url === '/') { res.writeHead(200, { 'content-type': 'text/plain' }); return res.end('Ollama is running'); }
    if (req.method === 'GET' && url === '/api/tags') return json(res, 200, { models: [...models.keys()].map(tagsRow) });
    if (req.method === 'GET' && url === '/api/ps') return json(res, 200, { models: [{ name: mock.loaded.model, model: mock.loaded.model,
      size: 1000, context_length: mock.loaded.context, expires_at: new Date(Date.now() + 300000).toISOString() }] });
    if (req.method === 'POST' && url === '/api/show') {
      let body = {};
      try { body = JSON.parse(raw); } catch { /* ignored */ }
      const id = models.has(body.model) ? body.model : LARGE_MODEL, n = models.get(id);
      return json(res, 200, { model: id, size: 1000, capabilities: ['completion', 'tools'], parameters: '', modelfile: '',
        details: { format: 'gguf', family: 'llama', parameter_size: '1B', quantization_level: 'Q4_0', context_length: n },
        model_info: { 'general.architecture': 'llama', 'llama.context_length': n } });
    }
    if (req.method === 'POST' && url === '/api/chat') {
      mock.busy++;
      try {
        let body = {};
        try { body = JSON.parse(raw); } catch { /* failed below */ }
        const messages = Array.isArray(body.messages) ? body.messages : [];
        if (messages.length === 0) {
          const id = models.has(body.model) ? body.model : LARGE_MODEL;
          mock.loaded = { model: id, context: models.get(id) };
          return json(res, 200, { model: id, done: true, done_reason: 'load' });
        }
        const tokens = Math.ceil(Buffer.byteLength(raw, 'utf8') / 4);
        const rec = { n: requests.length + 1, model: body.model, tokens, bytes: Buffer.byteLength(raw, 'utf8'), tools: (body.tools ?? []).length, body };
        requests.push(rec);
        fs.writeFileSync(path.join(dir, String(rec.n).padStart(4, '0') + '.json'), raw);
        const prompt = lastUser(body);
        let text = 'GS-OTHER answered';
        if (/Write a continuation BRIEF/i.test(prompt)) text = HANDOFF_BRIEF;
        else if (/^(PREVIOUS HISTORICAL SUMMARY \(data\):|NEXT HISTORICAL SOURCE CHUNK)/.test(prompt)) text = SUMMARY_BRIEF;
        else if (/GS-SMALL/.test(prompt)) text = 'GS-SMALL answered';
        else if (/GS-LARGE/.test(prompt)) text = 'GS-LARGE answered';
        const now = new Date().toISOString();
        if (!body.stream) return json(res, 200, { model: body.model, done: true, done_reason: 'stop',
          message: { role: 'assistant', content: text }, prompt_eval_count: tokens, eval_count: 5 });
        res.writeHead(200, { 'content-type': 'application/x-ndjson' });
        res.write(JSON.stringify({ model: body.model, created_at: now, message: { role: 'assistant', content: text }, done: false }) + '\n');
        res.write(JSON.stringify({ model: body.model, created_at: now, message: { role: 'assistant', content: '' }, done: true,
          done_reason: 'stop', prompt_eval_count: tokens, eval_count: 5 }) + '\n');
        return res.end();
      } finally { mock.busy--; mock.last = Date.now(); }
    }
    strays.push(req.method + ' ' + url);
    return json(res, 404, { error: 'not served by this mock' });
  };
  const server = http.createServer((req, res) => { handle(req, res).catch((err) => { strays.push('mock error: ' + err.stack); res.destroy(); }); });
  await new Promise((resolve, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolve); });
  mock.port = server.address().port;

  // The discovery listener: the same scripted daemon on the one address credential discovery probes, so
  // the probe reaches a daemon instead of being refused. Every call is printed and kept as evidence; the
  // ephemeral endpoint above and its enrollment answers stay exactly as they were.
  const discoveryServer = http.createServer((req, res) => {
    const url = req.url.split('?')[0];
    const started = Date.now();
    res.on('finish', () => {
      const call = { method: req.method, path: url, status: res.statusCode, ms: Date.now() - started };
      discovery.push(call);
      console.log('discovery call on ' + DISCOVERY_ENDPOINT + ' | ' + JSON.stringify(call));
    });
    // observeRelayCloud reads /api/status first and stops when cloud is disabled, so /api/me is never
    // asked for and the account row stays absent without a failed read.
    if (req.method === 'GET' && url === '/api/status') return json(res, 200, { cloud: { disabled: true } });
    return handle(req, res).catch((err) => { strays.push('discovery mock error: ' + err.stack); res.destroy(); });
  });
  try {
    await new Promise((resolve, reject) => {
      discoveryServer.once('error', reject);
      discoveryServer.listen(DISCOVERY_PORT, DISCOVERY_HOST, resolve);
    });
  } catch (err) {
    // Nothing may hold the discovery address: the fixture would then be proving against another listener.
    server.close();
    server.closeAllConnections();
    throw new Error('the Ollama discovery address ' + DISCOVERY_ENDPOINT + ' could not be bound on this runner (' +
      (err.code ?? err.message) + '); the fixture answers credential discovery there, so a listener already on it makes the proof invalid');
  }

  mock.close = () => {
    for (const listener of [server, discoveryServer]) { listener.close(); listener.closeAllConnections(); }
    try { fs.writeFileSync(path.join(dir, 'discovery-calls.json'), JSON.stringify(discovery, null, 1)); } catch { /* the evidence folder is gone */ }
  };
  return mock;
}

// Admin > Providers > Add account > Ollama with its optional local endpoint filled in.
async function connectOllama(ui) {
  const { page } = ui;
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await page.getByRole('button', { name: 'Add account', exact: true }).click();
  const form = page.getByRole('form', { name: 'Add account' });
  await form.getByLabel('Provider', { exact: true }).selectOption('ollama-local');
  await form.getByLabel('Endpoint (optional)', { exact: true }).fill('http://127.0.0.1:' + ui.mock.port);
  await form.getByText(new RegExp('Using http://127\\.0\\.0\\.1:' + ui.mock.port)).waitFor({ timeout: 10000 });
  await form.getByRole('button', { name: 'Connect', exact: true }).click();
  await form.waitFor({ state: 'detached', timeout: 60000 });
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
}

async function chooseModel(ui, model) {
  const { page } = ui;
  const escaped = model.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  for (let attempt = 0; attempt < 3; attempt++) {
    await page.getByRole('button', { name: /Message model|Selected model for next message/ }).first().click();
    const menu = page.locator('.gormlinComposer__modelMenu');
    await menu.waitFor({ state: 'visible', timeout: 10000 }).catch(() => {});
    const row = menu.getByRole('button', { name: new RegExp(escaped) }).first();
    if (await row.isVisible().catch(() => false)) {
      await row.click();
      await page.getByRole('button', { name: new RegExp('^Selected model for next message: .*' + escaped) }).waitFor({ timeout: 30000 });
      return true;
    }
    await page.keyboard.press('Escape').catch(() => {});
    await sleep(1000);
    if (attempt === 1) await page.reload();
    await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  }
  throw new Error('model ' + model + ' was not offered in the Chat model picker');
}

async function readMeter(page) {
  const group = page.getByRole('group', { name: 'Context usage' });
  const text = await group.innerText({ timeout: 2000 }).catch(() => '');
  const meter = group.getByRole('meter').first();
  const valueText = await meter.getAttribute('aria-valuetext', { timeout: 2000 }).catch(() => '') ?? '';
  const measurement = await meter.getAttribute('data-measurement', { timeout: 2000 }).catch(() => '') ?? '';
  const m = /Context:\s*([\d,]+)\s+of\s+([\d,]+)\s+usable tokens/.exec(valueText);
  return { text: text.replace(/\s+/g, ' ').trim(), valueText, measurement,
    inputTokens: m ? Number(m[1].replace(/,/g, '')) : null, usableTokens: m ? Number(m[2].replace(/,/g, '')) : null };
}

function guideFacts(rec) {
  const systems = (rec?.body?.messages ?? []).filter((m) => m.role === 'system').map(userText);
  const standing = systems.find((t) => t.includes(HEADER)) ?? systems[0] ?? '';
  return {
    bytes: standing.length, startsFullGuide: standing.startsWith(guide), startsGuidePrefix: standing.startsWith(guidePrefix),
    containsGuideHeading: standing.includes(GUIDE_HEADING), containsFullGuide: standing.includes(guide),
    prefixOccurrences: occurrences(standing, guidePrefix), headerAt: standing.indexOf(HEADER),
    tools: (rec?.body?.tools ?? []).length,
  };
}

const mock = await startOllamaMock({ dir: path.join(run.evidence, 'ollama-requests') }).catch((err) => {
  console.log('FAIL the scripted Ollama daemon could be served | ' + JSON.stringify({ error: String(err.message ?? err) }));
  console.log('0 of 1 checks passed; the app was not started');
  process.exit(1);
});

await withApp(run, mock, async (ui) => {
  const { page } = ui;
  const start = ui.log.mark();
  await connectOllama(ui);
  await chooseModel(ui, LARGE_MODEL);
  await ui.shot('large-model-chosen');

  const largeMark = ui.log.mark();
  await sendPrompt(ui, 'GS-LARGE hello\n');
  const largeAnswered = await page.getByText('GS-LARGE answered', { exact: true }).waitFor({ timeout: 90000 }).then(() => true, () => false);
  await ui.quiet(3000);
  const largeReq = mock.requests.findLast((r) => r.model === LARGE_MODEL && /GS-LARGE/.test(lastUser(r.body)) && !isSummaryRequest(r.body));
  const largeCount = largeReq?.tokens ?? null;
  let largeMeter = await readMeter(page);
  await untilTrue(async () => {
    largeMeter = await readMeter(page);
    return largeReq !== undefined && largeMeter.inputTokens === largeCount && largeMeter.measurement === 'observed';
  }, 20000, 'the Chat meter shows the large model observed count').catch(() => {});
  largeMeter = await readMeter(page);
  const largeGuide = guideFacts(largeReq);
  const largeEvents = ui.log.after(largeMark).filter(isCompaction);

  check('the large-window turn is answered and its request carries the whole operating guide and tools',
    largeAnswered && largeReq !== undefined && largeGuide.startsFullGuide && largeGuide.containsGuideHeading &&
      largeGuide.containsFullGuide && largeGuide.prefixOccurrences === 1 && largeGuide.tools > 0,
    { answered: largeAnswered, model: largeReq?.model, guide_bytes: guideBytes, prefix_bytes: prefixBytes,
      request_bytes: largeReq?.bytes, ...largeGuide });

  check('the large-window turn has a provider-observed input count and no compaction',
    largeReq !== undefined && largeMeter.inputTokens === largeCount && largeMeter.measurement === 'observed' && largeEvents.length === 0,
    { provider_tokens: largeCount, meter: largeMeter, compaction_events: largeEvents.map((r) => r.msg) });

  // Select the smaller runner in the same chat (no checkpoint was created).
  const switchMark = ui.log.mark();
  await chooseModel(ui, SMALL_MODEL);
  let meterBefore = await readMeter(page);
  await untilTrue(async () => {
    meterBefore = await readMeter(page);
    return meterBefore.inputTokens !== null && meterBefore.valueText.includes(smallWindowText);
  }, 25000, `the Chat meter refreshed for the ${smallWindowText}-token target`).catch(() => {});
  meterBefore = await readMeter(page);
  await ui.shot('meter-before-send');
  const switchEvents = ui.log.after(switchMark).filter(isCompaction);

  check('the Chat meter before send no longer reports the previous model observed count',
    meterBefore.inputTokens !== null && largeCount !== null && meterBefore.inputTokens !== largeCount &&
      meterBefore.measurement === 'estimated' && meterBefore.valueText.includes(smallWindowText) &&
      meterBefore.valueText.includes('estimate of the next prepared request') &&
      !meterBefore.valueText.includes('used a different model or account') && switchEvents.length === 0,
    { previous_observed: largeCount, meter_before_send: meterBefore, compaction_events: switchEvents.map((r) => r.msg) });

  const smallMark = ui.log.mark();
  await sendPrompt(ui, 'GS-SMALL hello\n');
  const smallAnswered = await page.getByText('GS-SMALL answered', { exact: true }).waitFor({ timeout: 90000 }).then(() => true, () => false);
  await ui.quiet(4000);
  await ui.shot('after-small-turn');

  const after = ui.log.after(smallMark);
  const decisions = after.filter((r) => r.msg === 'message.context_preparation_decision');
  const decision = decisions.find((r) => r.model_id === SMALL_MODEL) ?? decisions.at(-1);
  const compactions = after.filter(isCompaction);
  const withheld = after.filter((r) => /tools withheld/i.test(r.msg || ''));
  const replaced = after.filter((r) => r.msg === 'message.context_measurement_replaces_other_model_count');
  const smallReqs = mock.requests.filter((r) => r.n > (largeReq?.n ?? 0) && r.model === SMALL_MODEL);
  const smallChat = smallReqs.findLast((r) => !isSummaryRequest(r.body) && /GS-SMALL/.test(lastUser(r.body))) ??
    smallReqs.filter((r) => !isSummaryRequest(r.body)).at(-1);
  const smallGuide = guideFacts(smallChat || {});
  const pick = (row, keys) => row ? Object.fromEntries(keys.filter((k) => k in row).map((k) => [k, row[k]])) : null;
  const smallDecision = pick(decision, ['input_tokens', 'status', 'measurement_source', 'measurement_reason',
    'automatic_summary', 'reason', 'window_tokens', 'model_id', 'usable_tokens', 'preparation_usable_tokens']);
  const swap = replaced.at(-1);

  check('preparation replaced the previous model observed count with an estimate of the request it sends',
    swap !== undefined && swap.stale_input_tokens === largeCount && typeof swap.estimated_input_tokens === 'number' &&
      swap.estimated_input_tokens !== largeCount && swap.window_tokens === SMALL_WINDOW,
    { previous_observed: largeCount, replacement: pick(swap, ['stale_input_tokens', 'estimated_input_tokens', 'window_tokens', 'model_id', 'window_source']), lines: replaced.length });

  check('the small-window preparation decision counts that estimate, not the old count, and does not compact',
    smallAnswered && decision !== undefined && decision.automatic_summary === false && decision.status === 'estimated' &&
      decision.measurement_source === 'local_estimate' && decision.measurement_reason === 'other_model_count_replaced' &&
      decision.input_tokens === swap?.estimated_input_tokens && decision.input_tokens !== largeCount && compactions.length === 0,
    { answered: smallAnswered, previous_observed: largeCount, decision: smallDecision, decisions: decisions.length,
      compaction_events: compactions.map((r) => r.msg) });

  const delta = meterBefore.inputTokens !== null && typeof decision?.input_tokens === 'number' ? meterBefore.inputTokens - decision.input_tokens : null;
  const meterFits = meterBefore.inputTokens !== null && meterBefore.usableTokens !== null &&
    meterBefore.inputTokens > 0 && meterBefore.inputTokens <= meterBefore.usableTokens;
  check('the Chat meter before send agrees with the request preparation count and fits the usable budget',
    delta !== null && Math.abs(delta) <= 200 && meterFits,
    { meter_before_send: meterBefore.inputTokens, usable_tokens: meterBefore.usableTokens,
      preparation_input_tokens: decision?.input_tokens, delta, absolute_delta: delta === null ? null : Math.abs(delta),
      meter_fits: meterFits });

  check(`the request encoded for the ${smallWindowText}-token runner carries the guide prefix, not the whole guide, and holds no tools`,
    smallChat !== undefined && smallGuide.startsGuidePrefix && !smallGuide.containsGuideHeading && !smallGuide.containsFullGuide &&
      smallGuide.prefixOccurrences === 1 && smallGuide.headerAt >= prefixBytes && smallGuide.tools === 0 && smallChat.tokens < largeCount,
    { model: smallChat?.model, guide_bytes: guideBytes, prefix_bytes: prefixBytes, request_bytes: smallChat?.bytes,
      provider_tokens: smallChat?.tokens, previous_observed: largeCount, ...smallGuide });

  check(`the host withheld the tool catalog at the ${smallWindowText}-token window`,
    smallChat !== undefined && smallGuide.tools === 0 && withheld.length > 0,
    { tools_in_small_request: smallGuide.tools, withheld_lines: withheld.map((r) => r.msg).slice(0, 3) });

  const errors = ui.log.after(start).filter((r) => r.level === 'ERROR');
  check('no error in the host log', errors.length === 0, errors.map((r) => r.msg).slice(0, 5));
});
