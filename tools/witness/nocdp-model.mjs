import fs from 'node:fs';
import path from 'node:path';

export function witnessBrowserRound({ body, res, log, prompt, turn, logPath, nextId }) {
  const requested = /^WITNESS_NOCDP (navigate|read_accessibility_tree|screenshot)(?: (\S+))?/.exec(prompt);
  // WITNESS_BROWSER {json}: one browser tool call with exactly these arguments (page canvas witness).
  // The host appends a status line to the user message; the JSON is the rest of the first line.
  const generic = /^WITNESS_BROWSER (\{[^\n]*\})/.exec(prompt);
  if (!body.stream || (!requested && !generic)) return false;
  const custom = generic ? JSON.parse(generic[1]) : null;
  const action = custom ? custom.action : requested[1];
  const url = custom ? custom.url : requested[2];
  const call = turn.flatMap(m => m.tool_calls || []).find(c => c.function?.name === 'browser');
  function chunk(delta, finish = null) {
    res.write('data: ' + JSON.stringify({ id: 'witness-browser', object: 'chat.completion.chunk',
      created: 1, model: 'witness-model', choices: [{ index: 0, delta, finish_reason: finish }] }) + '\n\n');
  }
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' });
  if (call) {
    const result = turn.find(m => m.role === 'tool' && m.tool_call_id === call.id);
    const images = turn.flatMap(m => Array.isArray(m.content) ? m.content : [])
      .filter(part => part.type === 'image_url').map(part => part.image_url.url);
    const files = [];
    for (const [i, image] of images.entries()) {
      const png = /^data:image\/png;base64,(.+)$/.exec(image);
      if (!png) continue;
      const file = path.join(path.dirname(logPath), action + '-' + i + '.png');
      fs.writeFileSync(file, Buffer.from(png[1], 'base64'));
      files.push(file);
    }
    fs.appendFileSync(path.join(path.dirname(logPath), 'browser-results.jsonl'), JSON.stringify({
      time: new Date().toISOString(), id: call.id, action, url, content: result?.content, files,
    }) + '\n');
    log({ kind: 'nocdp-browser-result', id: call.id, action, files });
    chunk({ role: 'assistant', content: 'Witness browser result received.' });
    chunk({}, 'stop');
  } else {
    const available = body.tools?.some(t => t.function?.name === 'browser');
    const name = available ? 'browser' : 'tool_search';
    const args = available ? (custom || { action, ...(url ? { url } : {}) }) : { query: 'select:browser' };
    chunk({ role: 'assistant', tool_calls: [{ index: 0, id: nextId(), type: 'function',
      function: { name, arguments: JSON.stringify(args) } }] });
    chunk({}, 'tool_calls');
  }
  res.end('data: [DONE]\n\n');
  return true;
}
