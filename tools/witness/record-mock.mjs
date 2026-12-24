// The scripted model and the request readers of goal-text.mjs and summary-cut.mjs.
// Every chat request body is saved whole and unchanged as requests/NNNN.json, because the checks compare requests.
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import path from 'node:path';

export const textOf = (m) => typeof m?.content === 'string' ? m.content : (m?.content ?? []).map((p) => p.text ?? '').join('');

// The raw bytes of one top-level field of a JSON object. Parsing and printing again would hide a changed escape.
export function rawField(raw, name) {
  let depth = 0;
  for (let i = 0; i < raw.length; i++) {
    const c = raw[i];
    if (c === '"') {
      const from = i;
      for (i++; raw[i] !== '"'; i++) if (raw[i] === '\\') i++;
      if (depth !== 1 || raw.slice(from + 1, i) !== name || raw[i + 1] !== ':') continue;
      const start = i + 2;
      let inner = 0;
      for (let j = start; j < raw.length; j++) {
        if (raw[j] === '"') { for (j++; raw[j] !== '"'; j++) if (raw[j] === '\\') j++; continue; }
        if (raw[j] === '[' || raw[j] === '{') inner++;
        else if (raw[j] === ']' || raw[j] === '}') { if (inner === 0) return raw.slice(start, j); inner--; }
        else if (raw[j] === ',' && inner === 0) return raw.slice(start, j);
      }
    } else if (c === '{' || c === '[') depth++;
    else if (c === '}' || c === ']') depth--;
  }
  return '';
}

// What a later request changed of an earlier one: null when it only grew.
export function prefixBreak(earlier, later) {
  const a = rawField(earlier.raw, 'messages');
  const b = rawField(later.raw, 'messages');
  if (a.length < 3 || b.length < 3) throw new Error('a request without messages cannot be compared');
  const why = [];
  if (rawField(earlier.raw, 'tools') !== rawField(later.raw, 'tools')) {
    const names = (r) => (r.body.tools ?? []).map((t) => t.function?.name);
    why.push({ part: 'tools', earlier: names(earlier).join(','), later: names(later).join(',') });
  }
  const next = b[a.length - 1];
  if (!(b.startsWith(a.slice(0, -1)) && (next === ',' || next === ']'))) {
    const x = earlier.body.messages.map((m) => JSON.stringify(m));
    const y = later.body.messages.map((m) => JSON.stringify(m));
    const i = x.findIndex((m, n) => m !== y[n]);
    if (i < 0) why.push({ part: 'messages', index: -1, note: 'same JSON values, other bytes' });
    else {
      let at = 0;
      while (at < x[i].length && x[i][at] === y[i]?.[at]) at++;
      why.push({ part: 'message', index: i, of: x.length, bytesAfter: x.slice(i).join().length, role: earlier.body.messages[i].role, offset: at,
        earlier: x[i].slice(Math.max(0, at - 40), at + 160), later: (y[i] ?? '(no such message)').slice(Math.max(0, at - 40), at + 160) });
    }
  }
  return why.length ? { earlier: earlier.n, later: later.n, earlierPhase: earlier.phase, phase: later.phase, why } : null;
}

// answer(record) returns { text } or { calls: [[name, args], ...] } or { status, error }, or a promise of one.
// countTokens(record) is what the mock's provider counts for a request. tls: { key, cert } serves https on 443.
export async function startRecordingMock({ dir, models, answer, countTokens, tls }) {
  fs.mkdirSync(dir, { recursive: true });
  const records = [];
  const strays = [];
  const mock = { records, strays, phase: 'start', last: Date.now(), busy: 0 };
  const handle = async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const url = req.url.split('?')[0];
    if (req.method === 'GET' && url === '/v1/models') {
      res.setHeader('Content-Type', 'application/json');
      return res.end(JSON.stringify({ object: 'list', data: models }));
    }
    if (req.method !== 'POST' || url !== '/v1/chat/completions') {
      strays.push(req.method + ' ' + url);
      res.writeHead(404, { 'Content-Type': 'application/json' });
      return res.end('{"error":{"message":"not served by this mock"}}');
    }
    const raw = Buffer.concat(chunks).toString('utf8');
    const rec = { n: records.length + 1, phase: mock.phase, raw, body: JSON.parse(raw) };
    records.push(rec);
    mock.busy++;
    fs.writeFileSync(path.join(dir, String(rec.n).padStart(4, '0') + '.json'), raw);
    try {
      rec.tokens = countTokens(rec);
      rec.answer = await answer(rec);
      send(rec, res);
    } finally { mock.busy--; mock.last = Date.now(); }
  };
  const listener = (req, res) => handle(req, res).catch((err) => { strays.push('mock error: ' + err.stack); res.destroy(); });
  const server = tls ? https.createServer(tls, listener) : http.createServer(listener);
  await new Promise((resolve, reject) => { server.once('error', reject); server.listen(tls ? 443 : 0, '127.0.0.1', resolve); });
  mock.port = server.address().port;
  mock.close = () => { server.close(); server.closeAllConnections(); };
  return mock;
}

function send(rec, res) {
  const { answer, n, body } = rec;
  if (answer.status) {
    res.writeHead(answer.status, { 'Content-Type': 'application/json' });
    return res.end(JSON.stringify({ error: answer.error }));
  }
  const id = 'mock-' + n;
  const model = body.model;
  const message = answer.calls
    ? { role: 'assistant', tool_calls: answer.calls.map(([name, args], index) => ({ index, id: `call_${n}_${index}`, type: 'function', function: { name, arguments: JSON.stringify(args) } })) }
    : { role: 'assistant', content: answer.text };
  const finish = answer.calls ? 'tool_calls' : 'stop';
  const usage = { prompt_tokens: rec.tokens, completion_tokens: 5, total_tokens: rec.tokens + 5, prompt_tokens_details: { cached_tokens: 0 } };
  if (!body.stream) {
    res.setHeader('Content-Type', 'application/json');
    return res.end(JSON.stringify({ id, object: 'chat.completion', created: 1, model, choices: [{ index: 0, message, finish_reason: finish }], usage }));
  }
  res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  const chunk = (choices, extra) => res.write('data: ' + JSON.stringify({ id, object: 'chat.completion.chunk', created: 1, model, choices, ...extra }) + '\n\n');
  chunk([{ index: 0, delta: message, finish_reason: null }]);
  chunk([{ index: 0, delta: {}, finish_reason: finish }]);
  chunk([], { usage });
  return res.end('data: [DONE]\n\n');
}
