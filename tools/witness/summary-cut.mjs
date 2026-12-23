// Run under WSL: node tools/witness/summary-cut.mjs /absolute/package/Gormlin [compat]
// A chat grows by file reads until Gormlin compacts it by itself, and the scripted provider refuses the summary requests
// as too long: with a count, without one, and always. The real OpenAI route only calls https://api.openai.com, so the
// whole run happens in a network namespace without any network, where that name is this mock with a throwaway certificate.
// With "compat" the same chat runs against an OpenAI-compatible host instead.
import { execFileSync, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startRecordingMock, textOf } from './record-mock.mjs';
import { scratch, withApp, connectCompat, connectOpenAI } from './record-app.mjs';

const compat = process.argv[3] === 'compat';
if (!compat && !process.env.WITNESS_NS) {
  const inside = 'ip link set lo up && h=$(mktemp) && echo "127.0.0.1 localhost api.openai.com" > $h && mount --bind $h /etc/hosts && '
    + 'echo 0 > /proc/sys/net/ipv4/ip_unprivileged_port_start && WITNESS_NS=1 exec unshare -U --map-user=' + process.getuid() + ' --map-group=' + process.getgid() + ' "$@"';
  process.exit(spawnSync('unshare', ['-Urnm', 'bash', '-c', inside, 'ns', process.execPath, ...process.argv.slice(1)], { stdio: 'inherit' }).status ?? 1);
}

const run = scratch('summary-cut');
const { check } = run;
let tls;
if (!compat) {
  const [key, cert] = ['key.pem', 'cert.pem'].map((f) => path.join(run.base, f));
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-keyout', key, '-out', cert, '-subj', '/CN=api.openai.com', '-addext', 'subjectAltName=DNS:api.openai.com'], { stdio: 'ignore' });
  tls = { key: fs.readFileSync(key), cert: fs.readFileSync(cert) };
  process.env.SSL_CERT_FILE = cert; // for the app this script starts
}

// Every line of every file is named once, so a lost, doubled or misplaced part shows.
const files = 14;
const lines = 240;
const mark = (set, f, l) => `MK-${set}-${String(f).padStart(2, '0')}-${String(l).padStart(4, '0')}`;
const fileOf = (set, f) => path.join(run.project, `${set}-${f}.txt`);
for (const set of ['a', 'b', 'c']) for (let f = 1; f <= files; f++) {
  fs.writeFileSync(fileOf(set, f), Array.from({ length: lines }, (_, l) => mark(set, f, l + 1) + ' "quoted" witness text that only fills the window of the model.').join('\n') + '\n');
}
const marksIn = (text) => text.match(/MK-[abc]-\d\d-\d{4}/g) ?? [];

const SOURCE = 'NEXT HISTORICAL SOURCE CHUNK (canonical data):\n';
const summaryText = (rec) => rec.body.messages.filter((m) => m.role === 'user').map(textOf).find((t) => t.startsWith('PREVIOUS HISTORICAL SUMMARY (data):'));
const isSummary = (rec) => summaryText(rec) !== undefined;
// The source bytes of a summary request without the author lines the host repeats at a cut.
const sourceOf = (rec) => { const t = summaryText(rec); return t.slice(t.indexOf(SOURCE) + SOURCE.length).replace(/\nATTRIBUTION \(source fragment\): .*\n/g, ''); };
const bytes = (s) => Buffer.byteLength(s);

const limit = 64000; // what the provider accepts for input and reply together
let mode = 'accept';
let reading = null; // { set, next } while a turn reads files
const overflow = (message) => ({ status: 400, error: { message, type: 'invalid_request_error', param: 'messages', code: 'context_length_exceeded' } });
function answer(rec) {
  if (isSummary(rec)) {
    const reserve = rec.body.max_completion_tokens ?? rec.body.max_tokens ?? 0;
    const earlier = mock.records.filter((r) => r !== rec && r.phase === rec.phase && isSummary(r));
    if (mode === 'count' && rec.tokens + reserve > limit) {
      return overflow(`This model's maximum context length is ${limit} tokens. However, your messages resulted in ${rec.tokens} tokens. Please reduce the length of the messages.`);
    }
    if (mode === 'refuse' || (mode === 'nocount' && earlier.length === 0)) return overflow('Your input exceeds the context window of this model. Please adjust your input and try again.');
    return { text: 'WITNESS-SUMMARY-' + rec.n };
  }
  if (reading && reading.next <= files) return { calls: [['fs', { action: 'read', path: fileOf(reading.set, reading.next++) }]] };
  if (reading) return { text: 'finished ' + rec.phase };
  return { text: 'plain answer to ' + rec.phase };
}
// A summary counts more tokens than Gormlin estimates (a third of its bytes), the chat fewer: what the live failure looked like.
// The compat host's model gets Gormlin's default window of 200,000, so its chat counts double to fill that.
const countTokens = (rec) => Math.ceil(bytes(rec.raw) / (isSummary(rec) || compat ? 2 : 4));
const model = compat ? 'witness-model' : 'gpt-4o';
const mock = await startRecordingMock({ dir: run.requests, models: [{ id: model, object: 'model', created: 1, owned_by: 'witness', ...(compat ? { context_length: 111616 } : {}) }], answer, countTokens, tls });

await withApp(run, mock, async (ui) => {
  const { page, shot } = ui;
  let mark0;
  const lines0 = (msg) => ui.log.after(mark0).filter((r) => r.msg === msg);
  const phase = (name, m, set) => { mock.phase = name; mode = m; reading = set ? { set, next: 1 } : null; mark0 = ui.log.mark(); };
  const inPhase = (p) => mock.records.filter((r) => r.phase === p);
  const summaries = (p) => inPhase(p).filter(isSummary);
  const cuts = () => lines0('message: context summary request cut').map((r) => Object.fromEntries(['chunk', 'cut', 'source_bytes_before', 'source_bytes_after', 'estimated_input_tokens', 'requested_tokens', 'limit_tokens', 'estimate_per_provider_token'].map((k) => [k, r[k]])));
  const sizes = (p) => summaries(p).map((r) => `#${r.n} ${bytes(sourceOf(r))} bytes ${r.tokens} tokens ${r.answer.status ? 'refused' : 'accepted'}`);
  const finished = (p) => page.getByText('finished ' + p, { exact: true }).waitFor({ timeout: 180000 });

  await (compat ? connectCompat : connectOpenAI)(ui, model);
  mock.phase = 'hello';
  await sendPrompt(ui, 'SC hello');
  await page.getByText('plain answer to hello', { exact: true }).waitFor();
  await page.getByRole('button', { name: /^Permission tier:/ }).click();
  await page.getByRole('option', { name: /^Full/ }).click();
  await ui.quiet();

  phase('counted', 'count', 'a');
  await sendPrompt(ui, 'SC counted: read the files');
  await finished('counted').catch(() => {});
  await sleep(1500);
  await shot('counted');
  const done = await page.getByText('finished counted', { exact: true }).isVisible();
  const c = summaries('counted');
  const auto = lines0('message: context compaction started').map((r) => r.kind + ' ' + r.source_bytes);
  check('10 the chat compacts by itself in the middle of the turn and the first summary request is refused', auto.length > 0 && c.length > 1 && c[0].answer.status === 400 && inPhase('counted').indexOf(c[0]) > 1, { compactions: auto, requests: sizes('counted') });
  check('10 the log has the cut with its numbers', cuts().length > 0 && cuts()[0].requested_tokens === c[0].tokens && cuts()[0].limit_tokens === limit
    && cuts()[0].source_bytes_before === bytes(sourceOf(c[0])) && cuts()[0].source_bytes_after === bytes(sourceOf(c[1])), cuts());
  check('10 the later requests are smaller and accepted', c.length > 1 && c.slice(1).every((r) => !r.answer.status && bytes(sourceOf(r)) < bytes(sourceOf(c[0]))), sizes('counted'));
  check('10 the turn goes on and finishes', done && reading.next === files + 1, { done, reads: reading.next - 1, ended: lines0('message: context compaction ended').map((r) => r.outcome + ' ' + r.cause) });
  if (compat) return;

  whole('11', 'counted', 'a');

  phase('uncounted', 'nocount', 'b');
  await sendPrompt(ui, 'SC uncounted: read the files');
  await finished('uncounted');
  await sleep(1500);
  await shot('uncounted');
  const u = cuts();
  const [u1, u2] = summaries('uncounted');
  const half = u.length ? bytes(sourceOf(u2)) / bytes(sourceOf(u1)) : 0;
  check('12 without a count the request is halved', u.length === 1 && u[0].requested_tokens === null && u2.tokens <= u1.tokens / 2 && u2.tokens > u1.tokens * 0.45, { half, cuts: u, requests: sizes('uncounted') });
  whole('12', 'uncounted', 'b');

  phase('refused', 'refuse', 'c');
  await sendPrompt(ui, 'SC refused: read the files');
  await untilTrue(() => lines0('message: context compaction ended').length > 0, 180000, 'the refused compaction ended');
  await ui.quiet(6000);
  await shot('refused');
  const r = summaries('refused');
  const failed = lines0('message: context summary failed').map((x) => x.cause);
  check('13 a provider that always refuses gets one request and three cuts', r.length === 4 && cuts().length === 3 && r.every((x, i) => i === 0 || bytes(sourceOf(x)) < bytes(sourceOf(r[i - 1]))) && failed.join() === 'summary_request_too_long',
    { requests: sizes('refused'), cuts: cuts().map((x) => x.cut), failed });
  const said = await page.getByText(/still too large/).allInnerTexts();
  check('13 the operator reads that the request was still too large', said.length > 0, said.map((s) => s.slice(0, 420)));
  const readBefore = reading.next - 1;

  phase('after', 'accept', null);
  await sendPrompt(ui, 'SC after: go on');
  const on = await page.getByText('plain answer to after', { exact: true }).waitFor({ timeout: 60000 }).then(() => true, () => false);
  await ui.quiet();
  await shot('after');
  const real = inPhase('after').filter((x) => !isSummary(x)).at(-1);
  const got = new Set([...summaries('after').flatMap((x) => marksIn(sourceOf(x))), ...(real ? marksIn(real.raw) : [])].filter((m) => m.startsWith('MK-c')));
  check('13 once the provider accepts, the chat goes on with what was read before', on && got.size >= (readBefore - 1) * lines, { on, requests: sizes('after'), filesRead: readBefore, linesKept: got.size, ended: lines0('message: context compaction ended').map((x) => x.outcome) });

  // The accepted requests of one phase, put together: whole, once, in order; and what they leave out is in the next request.
  function whole(point, p, set) {
    const started = lines0('message: context compaction started');
    const all = inPhase(p);
    let next = 0;
    started.forEach((s, k) => {
      const from = all.findIndex((x, i) => i >= next && isSummary(x));
      const to = all.findIndex((x, i) => i > from && !isSummary(x));
      next = to;
      const accepted = all.slice(from, to).filter((x) => !x.answer.status);
      const joined = accepted.map(sourceOf).join('');
      let parsed = false;
      try { JSON.parse(joined); parsed = true; } catch { /* reported below */ }
      const named = marksIn(joined).filter((m) => m.startsWith('MK-' + set));
      const found = [...new Set(named)]; // a part the cuts doubled still shows: the bytes are compared with the source's own
      const kept = marksIn(all[to].raw).filter((m) => m.startsWith('MK-' + set));
      const read = all.slice(0, to).filter((x) => x.answer.calls).length;
      const wanted = [];
      for (let f = 1; f <= read; f++) for (let l = 1; l <= lines; l++) wanted.push(mark(set, f, l));
      const before = k === 0 ? [] : wanted.slice(0, wanted.indexOf(found[0] ?? kept[0])); // an earlier compaction of this turn has these
      const rolling = accepted.every((x, i) => i === 0 || summaryText(x).includes(accepted[i - 1].answer.text));
      check(`${point} compaction ${k + 1} of ${p}: the accepted requests hold the history whole, once and in order`, parsed && bytes(joined) === s.source_bytes && [...before, ...found, ...kept].join() === wanted.join() && rolling,
        { accepted: accepted.length, bytes: bytes(joined), source_bytes: s.source_bytes, parsed, linesSummarized: found.length, linesKept: kept.length, linesRead: wanted.length, earlier: before.length, rolling });
      check(`${point} compaction ${k + 1} of ${p}: the history itself names each line once`, named.length === found.length, { linesNamed: named.length, lines: found.length });
    });
  }
});
