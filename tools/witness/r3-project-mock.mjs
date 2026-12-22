import fs from 'node:fs';
import http from 'node:http';

// Only scripted operations against the scenario's synthetic files and local model.
export async function startProbeMock(probes, logPath) {
  const log = (row) => fs.appendFileSync(logPath, JSON.stringify({ at: new Date().toISOString(), ...row }) + '\n');
  const messageText = (row) => typeof row?.content === 'string' ? row.content : (row?.content ?? []).map(part => part.text ?? '').join('');
  let serial = 0;
  const server = http.createServer(async (req, res) => {
    try {
      if (req.method === 'GET' && req.url === '/v1/models') {
        res.setHeader('Content-Type', 'application/json');
        return res.end(JSON.stringify({ object: 'list', data: [{ id: 'witness-model', object: 'model' }] }));
      }
      if (req.method !== 'POST' || req.url !== '/v1/chat/completions') {
        res.writeHead(404);
        return res.end('{}');
      }
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const { messages = [], tools = [], stream } = JSON.parse(Buffer.concat(chunks));
      const id = 'r3-' + ++serial;
      const userIndex = messages.findLastIndex(m => m.role === 'user');
      const prompt = messageText(messages[userIndex]);
      const calls = messages.slice(userIndex).flatMap(m => m.tool_calls ?? []);
      const last = messages.at(-1);
      let lane = 'other';
      let reply = 'Run 3 witness ready.';
      let request;
      const call = (name, args) => {
        const available = tools.some(t => t.function?.name === name);
        const use = available ? name : 'tool_search';
        if (!available && calls.some(c => c.function?.name === 'tool_search' && c.function.arguments.includes('select:' + name))) return;
        request = { id: 'call_' + id + '_' + use, type: 'function', function: {
          name: use, arguments: JSON.stringify(available ? args : { query: 'select:' + name }),
        } };
      };
      const probe = /^R3 P1 ([a-z0-9-]+)/.exec(prompt)?.[1];
      if (probe) {
        lane = probe;
        const step = probes.get(probe);
        if (step && !calls.some(c => c.function?.name === step.tool)) call(step.tool, step.args);
        reply = 'P1 ' + probe + ': ' + (last?.role === 'tool' ? messageText(last).slice(0, 850) : 'tool result unavailable');
      }
      const usage = { input: 10, output: 5 };
      log({ kind: 'request', id, lane, prompt: prompt.slice(0, 400), usage, call: request,
        result: last?.role === 'tool' ? { call: last.tool_call_id, text: messageText(last).slice(0, 3000) } : undefined });
      const delta = request ? { role: 'assistant', tool_calls: [{ index: 0, ...request }] } :
        { role: 'assistant', content: reply };
      const finish = request ? 'tool_calls' : 'stop';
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
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  return { port: server.address().port, close() { server.close(); server.closeAllConnections(); } };
}
