// A stdio MCP server for mcp-results.mjs, plain node, one JSON-RPC message per line.
// argv[2] is a journal: a line for each start, stop and tool call, with this process's id.
import fs from 'node:fs';
import readline from 'node:readline';
import { fixtures } from './mcp-results-fixtures.mjs';

const note = (row) => fs.appendFileSync(process.argv[2], JSON.stringify({ at: Date.now(), pid: process.pid, ...row }) + '\n');
note({ event: 'start' });
process.on('exit', () => note({ event: 'exit' }));
process.on('SIGTERM', () => process.exit(0));

const send = (id, body) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id, ...body }) + '\n');
const text = (value) => [{ type: 'text', text: value }];
const run = {
  short: () => ({ content: text(fixtures.short) }),
  large: () => ({ content: text(fixtures.large) }),
  structured: () => ({ content: text(JSON.stringify(fixtures.structured, null, 2)), structuredContent: fixtures.structured }),
  meta: () => ({ content: text('META-BODY'), _meta: { 'io.modelcontextprotocol/witness': 'RESERVED-META', 'witness.example/note': 'OPEN-META' } }),
  image: () => ({ content: [{ type: 'image', data: fixtures.png, mimeType: 'image/png' }] }),
  failing: () => ({ content: text('FAILING-TOOL-BODY'), isError: true }),
  seeded: (args) => Number.isInteger(args.seed) ? { content: text('SEED-OK ' + args.seed) }
    : { content: text('Invalid arguments: seed must be an integer, got ' + args.seed), isError: true },
};
const tools = Object.keys(run).map(name => ({ name, description: 'Witness tool ' + name,
  inputSchema: { type: 'object', properties: name === 'seeded' ? { seed: { type: 'integer' } } : {} } }));

readline.createInterface({ input: process.stdin }).on('line', (line) => {
  const { id, method, params } = JSON.parse(line);
  if (id === undefined) return;
  if (method === 'initialize') return send(id, { result: { protocolVersion: params.protocolVersion, capabilities: { tools: {} }, serverInfo: { name: 'witness', version: '1.0.0' } } });
  if (method === 'ping') return send(id, { result: {} });
  if (method === 'tools/list') return send(id, { result: { tools } });
  if (method === 'tools/call' && run[params.name]) {
    note({ event: 'call', tool: params.name, args: params.arguments });
    return send(id, { result: run[params.name](params.arguments ?? {}) });
  }
  send(id, { error: { code: -32601, message: 'method not found: ' + method } });
}).on('close', () => process.exit(0));
