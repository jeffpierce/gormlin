// Scripted OpenAI-compatible model for the Linux witness harness. It listens on
// loopback only and needs no credentials, so a scratch Gormlin profile can run
// real conversation turns. The prompt text picks the behaviour:
//   WITNESS_EXEC <secs>  -> one exec tool call that runs `sleep <secs>`
//   WITNESS_SLOW <secs>  -> text streamed in small chunks for <secs> seconds
//   WITNESS_GOAL <secs>  -> in a goal's objective: each continuation turn runs `sleep <secs>`
//   WITNESS_DAG <secs>   -> loads the dag tool, then submits a one-task run whose task runs
//                           `sleep <secs>` (the worker's prompt carries WITNESS_EXEC <secs>)
//   WITNESS_IMAGE <path> -> one fs read of <path> (an image); the next request logs has_image,
//                           image_after_tool and the part types it received (shapes)
//   WITNESS_COMPACT      -> calls introspect compact_controlled with a handoff that carries
//                           WITNESS_HANDOFF_MARKER (the next request should hold the marker
//                           and no longer hold the WITNESS_COMPACT prompt)
//   anything else        -> a one-line reply
// After a tool result comes back the reply is "tool-result-seen". Every request
// is appended to <log> as one JSON line (the harness reads it to correlate).
import http from 'node:http';
import fs from 'node:fs';

export function startMockModel({ port = 0, logPath }) {
  const log = (o) => fs.appendFileSync(logPath, JSON.stringify({ at: new Date().toISOString(), ...o }) + '\n');
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const url = req.url.split('?')[0];
      if (req.method === 'GET' && url.endsWith('/models')) {
        log({ kind: 'models' });
        res.setHeader('content-type', 'application/json');
        return res.end(JSON.stringify({ object: 'list', data: [{ id: 'witness-model', object: 'model' }] }));
      }
      if (req.method === 'POST' && url.endsWith('/chat/completions')) {
        let body = {};
        try { body = JSON.parse(Buffer.concat(chunks).toString('utf8')); } catch { /* logged below */ }
        return chat(body, res, log);
      }
      if (req.method === 'GET' && url.startsWith('/download/')) {
        // A file the browser must save, not show (browser-download scenario).
        const name = decodeURIComponent(url.slice('/download/'.length)) || 'witness.txt';
        log({ kind: 'download', name });
        res.writeHead(200, { 'content-type': 'application/octet-stream', 'content-disposition': `attachment; filename="${name}"` });
        return res.end('gormlin witness download\n');
      }
      log({ kind: 'unhandled', method: req.method, url });
      res.statusCode = 404;
      res.end('{}');
    });
  });
  return new Promise((resolve) => server.listen(port, '127.0.0.1', () => resolve({ server, port: server.address().port })));
}

let callSeq = 0; // tool call ids stay unique across the whole conversation

function text(m) {
  if (typeof m?.content === 'string') return m.content;
  if (Array.isArray(m?.content)) return m.content.map((p) => p.text || '').join('');
  return '';
}

function chat(body, res, log) {
  const msgs = body.messages || [];
  // On Chat Completions a tool round's images follow its tool messages as one user message of image_url parts
  // (internal/provider/openai/chat_tool_images.go); that message belongs to the tool round, not a new prompt.
  const imageAfterTool = (i) => msgs[i]?.role === 'user' && msgs[i - 1]?.role === 'tool' && Array.isArray(msgs[i].content) && msgs[i].content.some((p) => p.type === 'image_url');
  const last = msgs[imageAfterTool(msgs.length - 1) ? msgs.length - 2 : msgs.length - 1] || {};
  const tools = body.tools || [];
  const execTool = tools.map((t) => t.function).find((f) => f && f.name === 'exec');
  const lastUser = msgs.filter((m, i) => m.role === 'user' && !imageAfterTool(i)).pop();
  let prompt = text(lastUser);
  // A goal continuation prompt carries no objective text; the objective ("WITNESS_GOAL <secs>") sits earlier in the context.
  if (/Continue the active goal/.test(prompt)) {
    // The active goal's objective is in the system context. Older user messages that survive a compaction or an earlier
    // scenario can carry a stale "WITNESS_GOAL <n>", so look at the system context first.
    const goalIn = (list) => list.map(text).join('\n').match(/WITNESS_GOAL (\d+)/g)?.pop();
    const goal = goalIn(msgs.filter((m) => m.role === 'system')) || goalIn(msgs);
    if (goal) prompt = goal.replace('GOAL', 'EXEC');
  }
  const thisTurn = msgs.slice(msgs.lastIndexOf(lastUser)); // only what happened since the latest user message
  const mode = /WITNESS_EXEC (\d+)/.exec(prompt) || /WITNESS_SLOW (\d+)/.exec(prompt) || /WITNESS_DAG (\d+)/.exec(prompt);
  if (process.env.WITNESS_DUMP_TOOLS && tools.length) fs.writeFileSync(process.env.WITNESS_DUMP_TOOLS, JSON.stringify(tools, null, 1));
  if (last.role === 'tool') log({ kind: 'tool-result', for: last.tool_call_id, content: text(last).slice(0, 600) });
  const everything = msgs.map(text).join('\n');
  log({ kind: 'chat', stream: !!body.stream, messages: msgs.length, last_role: last.role, tool_count: tools.length, has_exec: !!execTool, mode: mode?.[0] || '', prompt: prompt.slice(0, 160),
    has_handoff_marker: everything.includes('WITNESS_HANDOFF_MARKER'), has_compact_prompt: everything.includes('witness compact WITNESS_COMPACT'), keyframe: [...text(lastUser).matchAll(/\[hs [^\]]*\]/g)].pop()?.[0] || '',
    has_image: msgs.some((m) => Array.isArray(m.content) && m.content.some((p) => p.type === 'image_url' || p.type === 'image')),
    image_after_tool: msgs.some((m, i) => imageAfterTool(i)),
    // role:content part types of every message since the latest prompt (string content reads 'string')
    shapes: thisTurn.map((m) => m.role + ':' + (Array.isArray(m.content) ? m.content.map((p) => p.type).join('+') : typeof m.content)) });
  const download = /WITNESS_DOWNLOAD (\S+)/.exec(prompt);
  if (body.stream && download && !thisTurn.some((m) => m.tool_calls?.some((c) => c.function?.name === 'browser'))) {
    res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
    const chunk = (delta, finish) => res.write(`data: ${JSON.stringify({ id: 'wit-1', object: 'chat.completion.chunk', created: 1, model: 'witness-model', choices: [{ index: 0, delta, finish_reason: finish || null }] })}\n\n`);
    chunk({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_browser_${++callSeq}`, type: 'function', function: { name: 'browser', arguments: JSON.stringify({ action: 'navigate', url: download[1] }) } }] });
    chunk({}, 'tool_calls');
    res.write('data: [DONE]\n\n');
    return res.end();
  }
  const image = /WITNESS_IMAGE (\S+)/.exec(prompt);
  if (body.stream && image && !thisTurn.some((m) => m.tool_calls?.some((c) => c.function?.name === 'fs'))) {
    res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
    const chunk = (delta, finish) => res.write(`data: ${JSON.stringify({ id: 'wit-1', object: 'chat.completion.chunk', created: 1, model: 'witness-model', choices: [{ index: 0, delta, finish_reason: finish || null }] })}\n\n`);
    chunk({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_fs_${++callSeq}`, type: 'function', function: { name: 'fs', arguments: JSON.stringify({ action: 'read', path: image[1] }) } }] });
    chunk({}, 'tool_calls');
    res.write('data: [DONE]\n\n');
    return res.end();
  }
  if (body.stream) { res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' }); }
  else { res.setHeader('content-type', 'application/json'); }
  const send = (delta, finish) => {
    const chunk = { id: 'wit-1', object: 'chat.completion.chunk', created: 1, model: 'witness-model', choices: [{ index: 0, delta, finish_reason: finish || null }] };
    res.write(`data: ${JSON.stringify(chunk)}\n\n`);
  };
  const done = (finish, usage) => {
    if (usage) res.write(`data: ${JSON.stringify({ id: 'wit-1', object: 'chat.completion.chunk', created: 1, model: 'witness-model', choices: [], usage })}\n\n`);
    res.write('data: [DONE]\n\n');
    res.end();
  };
  const usage = { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15 };
  if (!body.stream) { // only the connect probe uses this; keep it minimal
    return res.end(JSON.stringify({ id: 'wit-1', object: 'chat.completion', created: 1, model: 'witness-model', choices: [{ index: 0, message: { role: 'assistant', content: 'mock reply' }, finish_reason: 'stop' }], usage }));
  }
  if (mode && mode[0].startsWith('WITNESS_DAG') && !thisTurn.some((m) => m.tool_calls?.some((c) => c.function?.name === 'dag'))) {
    const call = (name, args) => { send({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_${name}_${++callSeq}`, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }); send({}, 'tool_calls'); return done('tool_calls', usage); };
    if (!tools.some((t) => t.function?.name === 'dag')) return call('tool_search', { query: 'select:dag' });
    return call('dag', { action: 'spec_submit', title: `witness run ${mode[1]}`, tasks: [{ key: 't1', title: 'witness long task', standing_agent_id: process.env.WITNESS_AGENT || 'agent:prime:main', instructions: `witness task WITNESS_EXEC ${mode[1]}`, depends_on: [] }] });
  }
  // WITNESS_CHILD: spawn one subagent (its own turn gets the plain 'mock reply'); its result comes back as a card.
  if (/WITNESS_CHILD/.test(prompt) && !thisTurn.some((m) => m.tool_calls?.some((c) => c.function?.name === 'spawn_agent'))) {
    const call = (name, args) => { send({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_${name}_${++callSeq}`, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }); send({}, 'tool_calls'); return done('tool_calls', usage); };
    if (!tools.some((t) => t.function?.name === 'spawn_agent')) return call('tool_search', { query: 'select:spawn_agent' });
    return call('spawn_agent', { standing_agent_id: process.env.WITNESS_AGENT || 'agent:prime:main', title: 'witness child labels', input: 'witness child task: reply in one line' });
  }
  if (/WITNESS_COMPACT/.test(prompt) && !thisTurn.some((m) => m.tool_calls?.some((c) => c.function?.name === 'introspect' && /compact_controlled/.test(c.function?.arguments || '')))) {
    const call = (name, args) => { send({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_${name}_${++callSeq}`, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }); send({}, 'tool_calls'); return done('tool_calls', usage); };
    if (!tools.some((t) => t.function?.name === 'introspect')) return call('tool_search', { query: 'select:introspect' });
    // Every role names one of the two databases the handoff itself creates, so the scratch Palace bootstrap can read them all.
    const db = 'witness_sessions';
    return call('introspect', { action: 'compact_controlled', session_summary: 'Witness session compacted in place',
      handoff: 'WITNESS_HANDOFF_MARKER: continue the witness work from here.',
      scope: { personal: db, shared: db, about: db, project: db, sessions: db, handoff: 'witness_handoff' } });
  }
  if (last.role === 'tool') { send({ role: 'assistant', content: 'tool-result-seen' }); send({}, 'stop'); return done('stop', usage); }
  if (mode && mode[0].startsWith('WITNESS_EXEC') && execTool) {
    const args = JSON.stringify({ command: `sleep ${mode[1]}`, ...(execTool.parameters?.properties?.timeout_seconds ? { timeout_seconds: Number(mode[1]) + 30 } : {}) });
    send({ role: 'assistant', content: null, tool_calls: [{ index: 0, id: `call_wit_exec_${++callSeq}`, type: 'function', function: { name: 'exec', arguments: args } }] });
    send({}, 'tool_calls');
    return done('tool_calls', usage);
  }
  if (mode && mode[0].startsWith('WITNESS_SLOW')) {
    const until = Date.now() + Number(mode[1]) * 1000;
    send({ role: 'assistant', content: 'slow ' });
    const tick = setInterval(() => {
      if (res.destroyed || res.writableEnded) { clearInterval(tick); log({ kind: 'slow-stream-closed' }); return; }
      if (Date.now() >= until) { clearInterval(tick); send({}, 'stop'); return done('stop', usage); }
      send({ content: '. ' });
    }, 500);
    res.on('close', () => { clearInterval(tick); log({ kind: 'slow-stream-closed' }); });
    return undefined;
  }
  send({ role: 'assistant', content: 'mock reply' }); send({}, 'stop'); return done('stop', usage);
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const { port } = await startMockModel({ port: Number(process.argv[2] || 0), logPath: process.argv[3] || '/tmp/mock-model.jsonl' });
  console.log(`mock model on http://127.0.0.1:${port}/v1`);
}
