import fs from 'node:fs';
import http from 'node:http';

// Only scripted operations against the scenario's synthetic files and local model.
// A probe is one call ({ tool, args }), or { next(answers) } for more than one: next gets every answer of the turn
// so far ({ tool, args, text }, tool_search left out) and returns the calls of the next message, or nothing to
// finish. A Jobs worker's prompt starts a probe with 'R3 WORKER <name>' anywhere in it.
// answer sees every request first: { id, prompt, messages, tools } where messages are this turn's, from its prompt
// on. It returns nothing (the probes answer), or { lane, calls: [{ tool, args }], text, status, waitMs }: several
// calls go out in one message, and a status sends that HTTP error instead of an answer. onImages sees the image parts
// that followed a tool result; model adds fields to the listed model; watch lists texts to report when a turn's messages hold them.
export async function startProbeMock(probes, logPath, { answer, onImages, watch = [], model } = {}) {
  const log = (row) => fs.appendFileSync(logPath, JSON.stringify({ at: new Date().toISOString(), ...row }) + '\n');
  const messageText = (row) => typeof row?.content === 'string' ? row.content : (row?.content ?? []).map(part => part.text ?? '').join('');
  let serial = 0;
  const server = http.createServer(async (req, res) => {
    try {
      if (req.method === 'GET' && req.url === '/v1/models') {
        res.setHeader('Content-Type', 'application/json');
        return res.end(JSON.stringify({ object: 'list', data: [{ id: 'witness-model', object: 'model', ...model }] }));
      }
      if (req.method !== 'POST' || req.url !== '/v1/chat/completions') {
        res.writeHead(404);
        return res.end('{}');
      }
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const { messages = [], tools = [], stream } = JSON.parse(Buffer.concat(chunks));
      const id = 'r3-' + ++serial;
      // A tool round's images follow its tool messages as one user message; it is not a new prompt.
      const toolImages = (i) => messages[i]?.role === 'user' && messages[i - 1]?.role === 'tool' && Array.isArray(messages[i].content)
        && messages[i].content.some(part => part.type === 'image_url');
      const userIndex = messages.findLastIndex((m, i) => m.role === 'user' && !toolImages(i));
      const prompt = messageText(messages[userIndex]);
      const calls = messages.slice(userIndex).flatMap(m => m.tool_calls ?? []);
      const last = messages.at(toolImages(messages.length - 1) ? -2 : -1);
      let lane = 'other';
      let reply = 'Run 3 witness ready.';
      const requests = [];
      const call = (name, args) => {
        const available = tools.some(t => t.function?.name === name);
        const use = available ? name : 'tool_search';
        if (!available && calls.some(c => c.function?.name === 'tool_search' && c.function.arguments.includes('select:' + name))) return;
        if (!available && requests.length) return; // one tool_search loads the tool for all of them
        requests.push({ id: 'call_' + id + '_' + use + (requests.length ? '_' + requests.length : ''), type: 'function', function: {
          name: use, arguments: JSON.stringify(available ? args : { query: 'select:' + name }),
        } });
      };
      const probe = (/^R3 P1 ([a-z0-9-]+)/.exec(prompt) ?? /R3 WORKER ([a-z0-9-]+)/.exec(prompt))?.[1];
      if (probe) {
        lane = probe;
        const step = probes.get(probe);
        if (step?.next) {
          const answers = calls.filter(c => c.function?.name !== 'tool_search').map(c => ({ tool: c.function.name, args: JSON.parse(c.function.arguments),
            text: messageText(messages.findLast(m => m.role === 'tool' && m.tool_call_id === c.id)) }));
          for (const want of await step.next(answers) ?? []) call(want.tool, want.args);
        } else if (step && !calls.some(c => c.function?.name === step.tool)) call(step.tool, step.args);
        reply = 'P1 ' + probe + ': ' + (last?.role === 'tool' ? messageText(last).slice(0, 850) : 'tool result unavailable');
      }
      const scripted = await answer?.({ id, prompt, messages: messages.slice(userIndex), tools });
      if (scripted) {
        lane = scripted.lane ?? lane;
        reply = scripted.text ?? reply;
        for (const step of scripted.calls ?? []) call(step.tool, step.args);
      }
      const usage = { input: 10, output: 5 };
      const images = toolImages(messages.length - 1) ? messages.at(-1).content.filter(part => part.type === 'image_url').map(part => part.image_url.url) : [];
      if (images.length) onImages?.(lane, images);
      log({ kind: 'request', id, lane, prompt: prompt.slice(0, 400), usage, call: requests[0], calls: requests.length > 1 ? requests : undefined, status: scripted?.status,
        watched: watch.filter(text => JSON.stringify(messages.slice(userIndex)).includes(text)), images: images.length || undefined,
        result: last?.role === 'tool' ? { call: last.tool_call_id, text: messageText(last) } : undefined });
      if (scripted?.waitMs) await new Promise(r => setTimeout(r, scripted.waitMs));
      if (scripted?.status) {
        res.writeHead(scripted.status, { 'Content-Type': 'application/json' });
        return res.end(JSON.stringify({ error: { message: scripted.text ?? 'scripted failure', type: 'witness_error' } }));
      }
      const delta = requests.length ? { role: 'assistant', tool_calls: requests.map((r, index) => ({ index, ...r })) } :
        { role: 'assistant', content: reply };
      const finish = requests.length ? 'tool_calls' : 'stop';
      const tokens = {
        prompt_tokens: usage.input, completion_tokens: usage.output, total_tokens: usage.input + usage.output,
        prompt_tokens_details: { cached_tokens: 0, cache_write_tokens: 0 },
      };
      if (!stream) {
        res.setHeader('Content-Type', 'application/json');
        return res.end(JSON.stringify({ id, object: 'chat.completion', model: 'witness-model', choices: [{ index: 0, message: delta, finish_reason: finish }], usage: tokens }));
      }
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      const chunk = (choices, extra) => res.write('data: ' + JSON.stringify({ id, model: 'witness-model', object: 'chat.completion.chunk', choices, ...extra }) + '\n\n');
      chunk([{ index: 0, delta, finish_reason: null }]);
      chunk([{ index: 0, delta: {}, finish_reason: finish }]);
      chunk([], { usage: tokens });
      res.end('data: [DONE]\n\n');
    } catch (err) {
      log({ kind: 'mock-error', error: String(err) });
      res.destroy();
    }
  });
  // Node closes an idle connection after 5 s, just when a tool that took that long sends its result back: an EOF.
  server.keepAliveTimeout = 600000;
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  return { port: server.address().port, close() { server.close(); server.closeAllConnections(); } };
}
