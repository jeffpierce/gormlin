// OpenAI as far as a ChatGPT sign-in and one answer need it: the pages a person signs in on, the token exchange,
// the model list and a reply. fake-openai.sh makes the Mac send the app here. Tokens are as long as real ones.
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import path from 'node:path';

export const PERSON = { email: 'slow.person@example.com', password: 'right-password', code: '271828' };
const CLIENT = 'witness-issued-client';
const PROXY_PORT = 8443; // fake-openai.sh sets it
const b64 = (value) => Buffer.from(typeof value === 'string' ? value : JSON.stringify(value)).toString('base64url');
const page = (body) => `<!doctype html><meta charset="utf-8"><title>Sign in</title><h1>Sign in</h1>${body}`;
const form = (id, step, fields, note = '') => page(`${note && `<p role="alert">${note}</p>`}<form method="post" action="/witness/${step}"><input type="hidden" name="id" value="${id}">${fields}<button>Continue</button></form>`);
const passwordForm = (id, note) => form(id, 'password', '<label>Email <input name="email"></label><label>Password <input name="password" type="password"></label>', note);
const codeForm = (id, note) => form(id, 'code', '<label>Code <input name="code"></label>', note);

export async function startFakeOpenAI({ dir, reply, trace = () => {} }) {
  const { privateKey, publicKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
  const signIns = new Map(); // by state: what the app asked for
  const seen = { opened: [], exchanges: 0, refused: [], answers: 0 };
  const server = https.createServer({ key: fs.readFileSync(path.join(dir, 'server.key')), cert: fs.readFileSync(path.join(dir, 'server.crt')) }, async (req, res) => {
    const url = new URL(req.url, `https://${req.headers.host}`);
    const chunks = []; for await (const chunk of req) chunks.push(chunk);
    const body = Buffer.concat(chunks).toString('utf8');
    const html = (text) => { res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }); res.end(text); };
    const json = (value, status = 200) => { res.writeHead(status, { 'content-type': 'application/json' }); res.end(JSON.stringify(value)); };
    const refuse = (why) => { seen.refused.push(why); json({ error: 'invalid_grant' }, 400); };

    if (url.pathname === '/api/accounts/authorize') {
      const asked = Object.fromEntries(url.searchParams);
      signIns.set(asked.state, asked);
      seen.opened.push(url.href);
      return html(passwordForm(asked.state));
    }
    if (url.pathname.startsWith('/witness/')) {
      const typed = Object.fromEntries(new URLSearchParams(body));
      const asked = signIns.get(typed.id);
      if (!asked) return html(page('<p role="alert">This sign-in is not known.</p>'));
      if (url.pathname === '/witness/password') return html(typed.email === PERSON.email && typed.password === PERSON.password ? codeForm(typed.id) : passwordForm(typed.id, 'Wrong email or password. Try again.'));
      if (typed.code !== PERSON.code) return html(codeForm(typed.id, 'Wrong code. Try again.'));
      const back = new URL(asked.redirect_uri);
      asked.code = crypto.randomUUID();
      back.search = new URLSearchParams({ code: asked.code, state: asked.state, client_id: CLIENT, iss: 'https://auth.openai.com' });
      res.writeHead(303, { location: back.href });
      return res.end();
    }
    if (url.pathname === '/api/accounts/oauth/token') {
      const sent = Object.fromEntries(new URLSearchParams(body));
      const asked = [...signIns.values()].find((one) => one.code !== undefined && one.code === sent.code);
      if (sent.grant_type !== 'authorization_code' || !asked) return refuse(`token request: ${sent.grant_type}, known code: ${Boolean(asked)}`);
      if (crypto.createHash('sha256').update(sent.code_verifier).digest('base64url') !== asked.code_challenge) return refuse('code verifier');
      asked.code = undefined;
      seen.exchanges++;
      const now = Math.floor(Date.now() / 1000);
      const signed = `${b64({ alg: 'RS256', kid: 'witness' })}.${b64({ iss: 'https://auth.openai.com', sub: 'witness-person', aud: CLIENT, iat: now, exp: now + 3600, nonce: asked.nonce })}`;
      return json({ access_token: `witness-access-${'a'.repeat(3000)}`, refresh_token: `witness-refresh-${'r'.repeat(400)}`, token_type: 'Bearer', expires_in: 86400, scope: asked.scope,
        id_token: `${signed}.${crypto.sign('sha256', Buffer.from(signed), privateKey).toString('base64url')}` });
    }
    if (url.pathname === '/.well-known/jwks.json') return json({ keys: [{ ...publicKey.export({ format: 'jwk' }), kid: 'witness', use: 'sig', alg: 'RS256' }] });
    if (!String(req.headers.authorization).startsWith('Bearer witness-access-')) return json({ error: { message: 'no session' } }, 401);
    if (url.pathname === '/v1/models') return json({ models: [{ visibility: 'list', slug: 'witness-model', display_name: 'witness-model', context_window: 200000 }] });
    if (url.pathname === '/v1/responses' && req.method === 'POST') {
      seen.answers++;
      const id = `msg_${seen.answers}`;
      const output = [{ id, type: 'message', role: 'assistant', status: 'completed', content: [{ type: 'output_text', text: reply, annotations: [] }] }];
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      for (const event of [{ type: 'response.output_text.delta', item_id: id, content_index: 0, delta: reply },
        { type: 'response.completed', response: { id: `resp_${seen.answers}`, status: 'completed', output, usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 } } }]) res.write(`data: ${JSON.stringify(event)}\n\n`);
      return res.end('data: [DONE]\n\n');
    }
    seen.refused.push(`${req.method} ${url.host}${url.pathname}`);
    return json({ error: { message: 'the witness does not serve this' } }, 404);
  });
  server.on('connection', (socket) => trace(`connection from ${socket.remoteAddress}`));
  server.on('tlsClientError', (error) => trace(`refused by the caller: ${error.message}`));
  server.on('request', (req) => trace(`${req.method} ${req.headers.host}${req.url.slice(0, 60)}`));
  // Safari finds a site's address without the hosts file, but it obeys the Mac's proxy setting. So this Mac's proxy sends
  // OpenAI's two names here and everything else where it belongs.
  const proxy = http.createServer((_, res) => { res.writeHead(501); res.end(); });
  proxy.on('connect', (req, socket, head) => {
    const [host, port] = req.url.split(':');
    const here = host === 'auth.openai.com' || host === 'api.openai.com';
    const on = net.connect(Number(port), here ? '127.0.0.1' : host, () => { socket.write('HTTP/1.1 200 Connection Established\r\n\r\n'); on.write(head); on.pipe(socket); socket.pipe(on); });
    on.on('error', () => socket.destroy());
    socket.on('error', () => on.destroy());
  });
  const listen = (on, port, address) => new Promise((resolve, reject) => { on.once('error', reject); on.listen(port, address, resolve); });
  await listen(server, 443, '::'); // macOS lets anyone listen on 443 on every address
  await listen(proxy, PROXY_PORT, '127.0.0.1');
  return { seen, close: () => { server.close(); proxy.close(); } };
}
