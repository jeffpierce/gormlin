// worker-guide: the built-in operating prompt reaches the model ahead of the standing-agent block.
// Run under WSL against the packaged Linux build:
//   node tools/witness/worker-guide.mjs /absolute/package/Gormlin [--guide /path/to/gormlin.md]
// A scripted model plays one ordinary chat, one DAG worker and one spawned subagent. Every request of each
// must carry the whole guide exactly once, as its first system message, before the replacement-policy
// header and the standing-agent block, and the guide must not also be advertised in the skills index.
// The worker has task_complete and submits its report; the chat receives that result.
// Only counts, outcomes and byte lengths are printed: no prompt, instruction body or tool payload.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startRecordingMock, textOf } from './record-mock.mjs';
import { scratch, withApp, connectCompat } from './record-app.mjs';

const run = scratch('worker-guide');
const { check } = run;

// The bytes the host embeds; internal/provider/standing_instructions.go trims the file's trailing newlines.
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
const guideBytes = Buffer.byteLength(guide);
const HEADER = 'Gormlin standing-agent replacement policy:';
const BLOCK = 'Current standing-agent block begins.';
const INDEX = 'Skills available to you (load one with the introspect tool';
const SKILL = 'how-gormlin-works';
const WORKER = 'WG-WORKER';
const CHILD = 'WG-CHILD';
const REPORT = 'WG-REPORT the worker finished';
const CHILD_DONE = 'WG-CHILD-DONE the helper finished';

const occurrences = (hay, needle) => {
  let n = 0;
  for (let i = hay.indexOf(needle); i >= 0; i = hay.indexOf(needle, i + needle.length)) n++;
  return n;
};
const users = (rec) => rec.body.messages.filter((m) => m.role === 'user').map(textOf);
const called = (rec, name) => rec.body.messages.some((m) => (m.tool_calls ?? []).some((c) => c.function.name === name));
const hasTool = (rec, name) => Boolean(rec) && (rec.body.tools ?? []).some((t) => t.function?.name === name);
// The chat opens with a hello that sets the tier; the worker and the subagent open with their brief.
const kind = (rec) => {
  const all = users(rec);
  const first = all[0] ?? '';
  if (first.includes(CHILD)) return 'child';
  if (first.includes(WORKER)) return 'worker';
  return first.includes('WG-HELLO') || all.some((t) => t.includes('WG-PARENT')) ? 'parent' : 'other';
};

function answer(rec) {
  const which = kind(rec);
  if (which === 'child') return { text: CHILD_DONE };
  if (which === 'worker') return called(rec, 'task_complete') ? { text: 'WG-CLOSING worker words' } : { calls: [['task_complete', { report: REPORT }]] };
  if (which !== 'parent' || !users(rec).some((t) => t.includes('WG-PARENT'))) return { text: 'WG-HELLO answered' };
  const searches = rec.body.messages.flatMap((m) => m.tool_calls ?? []).filter((c) => c.function.name === 'tool_search').length;
  const missing = ['dag', 'spawn_agent'].filter((name) => !hasTool(rec, name));
  if (missing.length && searches >= 3) return { text: 'WG-PARENT cannot load ' + missing.join(',') };
  if (missing.length) return { calls: [['tool_search', { query: 'select:' + missing.join(',') }]] };
  if (!called(rec, 'dag')) {
    return { calls: [['dag', { action: 'spec_submit', title: 'witness guide run', tasks: [
      { key: 'guide', title: 'witness guide task', standing_agent_id: 'agent:prime:main', instructions: WORKER + ' does the scripted work', depends_on: [] },
    ] }]] };
  }
  if (!called(rec, 'spawn_agent')) {
    return { calls: [['spawn_agent', { standing_agent_id: 'agent:prime:main', title: 'witness guide child', input: CHILD + ' does the scripted work' }]] };
  }
  return { text: 'WG-PARENT answered ' + rec.n };
}

const mock = await startRecordingMock({ dir: run.requests, models: [{ id: 'witness-model', object: 'model' }], answer, countTokens: (rec) => Math.ceil(rec.raw.length / 4) });
const requests = (which) => mock.records.filter((r) => kind(r) === which);

// Where the guide is in one request: how often, in which message, and around which framing.
function guideFacts(rec) {
  const messages = rec.body.messages ?? [];
  const texts = messages.map(textOf);
  const at = texts.findIndex((t) => t.includes(guide));
  const content = at >= 0 ? texts[at] : '';
  return {
    occurrences: texts.reduce((n, t) => n + occurrences(t, guide), 0),
    systemIndex: at >= 0 && messages[at].role === 'system' ? at : -1,
    guideAt: content.indexOf(guide),
    headerAt: content.indexOf(HEADER),
    blockAt: content.indexOf(BLOCK),
    systemBytes: Buffer.byteLength(content),
  };
}

// Whether the skills index (or anything else) also offers the guide as a skill. The guide's own bytes are cut out
// first, so the answer does not depend on whether the index shares a message with it.
function skillFacts(rec) {
  const texts = (rec.body.messages ?? []).map((m) => textOf(m).split(guide).join(''));
  const outside = texts.join('\n') + '\n' + JSON.stringify(rec.body.tools ?? []);
  const index = texts.find((t) => t.includes(INDEX)) ?? '';
  const lines = index ? index.split('\n').filter((l) => l.startsWith('- ')) : [];
  return {
    outside: occurrences(outside, SKILL),
    indexLines: lines.length,
    listed: lines.some((l) => l === '- ' + SKILL || l.startsWith('- ' + SKILL + ':')),
  };
}

function judge(name, rows) {
  const facts = rows.map(guideFacts);
  const skills = rows.map(skillFacts);
  const first = facts[0] ?? {};
  check(name + ': every request carries the whole guide exactly once',
    rows.length > 0 && facts.every((f) => f.occurrences === 1),
    { requests: rows.length, guide_bytes: guideBytes, occurrences: facts.map((f) => f.occurrences).join(',') });
  check(name + ': the guide leads its system message and stands before the standing block',
    rows.length > 0 && facts.every((f) => f.systemIndex === 0 && f.guideAt === 0 && f.headerAt >= guide.length && f.blockAt > f.headerAt),
    { system_bytes: first.systemBytes, guide_at: first.guideAt, separator_bytes: first.headerAt - (first.guideAt + guide.length), header_at: first.headerAt, block_at: first.blockAt });
  check(name + ': the guide is not also offered as a built-in skill',
    rows.length > 0 && skills.every((s) => s.outside === 0 && !s.listed) && (name !== 'the chat' || skills.every((s) => s.indexLines > 0)),
    { name_outside_the_guide: skills.map((s) => s.outside).join(','), skill_index_lines: skills.map((s) => s.indexLines).join(',') });
}

// The chat's newest request: the report arrives in the turn after the task ends.
const lastChatRequest = () => requests('parent').at(-1);
const reportCount = () => {
  const last = lastChatRequest();
  if (!last) return -1;
  return Math.max(0, ...last.body.messages.filter((m) => m.role === 'user').map((m) => occurrences(textOf(m), REPORT)));
};

await withApp(run, mock, async (ui) => {
  const start = ui.log.mark();
  await connectCompat(ui, 'witness-model');
  // Spawning needs the Full tier, as in the other witnesses that spawn.
  await sendPrompt(ui, 'WG-HELLO\n');
  await ui.page.getByText('WG-HELLO answered', { exact: true }).waitFor();
  await ui.page.getByRole('button', { name: /^Permission tier:/ }).click();
  await ui.page.getByRole('option', { name: /^Full/ }).click();
  await ui.quiet();
  await sendPrompt(ui, 'WG-PARENT submit one DAG worker and one subagent, then report\n');
  await untilTrue(() => requests('worker').length > 0 && requests('child').length > 0, 150000, 'the worker and the subagent reached the model');
  await untilTrue(() => reportCount() > 0, 240000, 'the worker report reached the chat');
  await ui.quiet(4000);

  const parent = requests('parent'), worker = requests('worker'), child = requests('child');
  judge('the chat', parent);
  judge('the DAG worker', worker);
  judge('the spawned subagent', child);

  const judged = ui.log.after(start).filter((r) => r.msg === 'DAG worker turn judged');
  const workerFirst = worker[0];
  check('the worker has task_complete from its first request',
    hasTool(workerFirst, 'task_complete'),
    { worker_requests: worker.length, tools_carrying_task_complete: (workerFirst?.body.tools ?? []).filter((t) => t.function?.name === 'task_complete').length });
  check('the worker called task_complete and its task finished',
    judged.some((r) => r.decision === 'finished'),
    { judged: judged.map((r) => r.decision + (r.ended_by ? ':' + r.ended_by : '')).join(',') || 'none' });
  const delivered = ui.log.after(start).filter((r) => r.msg === 'message: child results delivered');
  check('the chat receives the worker report once',
    reportCount() === 1,
    { report_in_newest_chat_request: reportCount(), result_deliveries: delivered.length });
  const errors = ui.log.after(start).filter((r) => r.level === 'ERROR');
  check('no error in the host log', errors.length === 0, errors.map((r) => r.msg).slice(0, 5));
});
