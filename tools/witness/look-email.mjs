// A person signs in to ChatGPT, their email changes, and they sign in again on the same Gormlin account. OpenAI is a
// stand-in inside this machine. A picture after each step.
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';
import { setupWalk } from './first-day.mjs';

const OLD = { email: 'old.address@example.com', sub: 'user-one' };
const MOVED = { email: 'moved.address@example.com', sub: 'user-one' };
const NEW = { email: 'new.address@example.com', sub: 'user-one' };
const OTHER = { email: 'other.person@example.com', sub: 'user-two' };
const b64 = (value) => Buffer.from(JSON.stringify(value)).toString('base64url');
const pad = (n) => crypto.randomBytes(n).toString('base64url'); // tokens are as long as real ones

async function fakeOpenAI(dir, says) {
  const { privateKey, publicKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
  const signIns = new Map(), clients = new Map();
  const state = { person: OLD, opened: [], refused: [], refreshes: 0, lifetime: 61, endAll: () => { for (const client of clients.values()) client.ended = true; } };
  const server = https.createServer({ key: fs.readFileSync(path.join(dir, 'server.key')), cert: fs.readFileSync(path.join(dir, 'server.crt')) }, async (req, res) => {
    const url = new URL(req.url, `https://${req.headers.host}`);
    const chunks = []; for await (const chunk of req) chunks.push(chunk);
    const body = Buffer.concat(chunks).toString('utf8');
    const html = (text) => { res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }); res.end(`<!doctype html><meta charset="utf-8"><title>Sign in</title>${text}`); };
    const json = (value, status = 200) => { res.writeHead(status, { 'content-type': 'application/json' }); res.end(JSON.stringify(value)); };
    const refuse = (why) => { state.refused.push(why); says(`OpenAI refuses: ${why}`); json({ error: 'invalid_grant' }, 400); };
    const tokens = (id, scope, nonce) => {
      const client = clients.get(id), now = Math.floor(Date.now() / 1000), who = state.person;
      Object.assign(client, { access: `access-${pad(1200)}`, refresh: `refresh-${pad(900)}`, scope });
      const signed = `${b64({ alg: 'RS256', kid: 'witness' })}.${b64({ iss: 'https://auth.openai.com', sub: who.sub, email: who.email, aud: id, iat: now, exp: now + 3600, nonce })}`;
      return json({ access_token: client.access, refresh_token: client.refresh, token_type: 'Bearer', expires_in: client.lifetime, scope,
        id_token: `${signed}.${crypto.sign('sha256', Buffer.from(signed), privateKey).toString('base64url')}` });
    };
    if (url.pathname === '/api/accounts/authorize') {
      const asked = Object.fromEntries(url.searchParams);
      if (!signIns.has(asked.state)) says(`sign-in page asked for as client ${asked.client_id}, old ID token sent: ${asked.id_token_hint !== undefined}`);
      signIns.set(asked.state, asked);
      if (!state.opened.includes(url.href)) state.opened.push(url.href);
      return html(`<h1>Sign in</h1><form method="post" action="/witness/allow"><input type="hidden" name="id" value="${asked.state}"><p>${state.person.email}</p><button>Allow</button></form>`);
    }
    if (url.pathname === '/witness/allow') {
      const asked = signIns.get(new URLSearchParams(body).get('id'));
      const id = `issued-client-${clients.size + 1}`;
      clients.set(id, { ended: false, lifetime: state.lifetime });
      Object.assign(asked, { code: crypto.randomUUID(), issued: id });
      const back = new URL(asked.redirect_uri);
      back.search = new URLSearchParams({ code: asked.code, state: asked.state, client_id: id, iss: 'https://auth.openai.com' });
      res.writeHead(303, { location: back.href });
      return res.end();
    }
    if (url.pathname === '/api/accounts/oauth/token') {
      const sent = Object.fromEntries(new URLSearchParams(body)), client = clients.get(sent.client_id);
      if (!client || client.ended) return refuse(`${sent.grant_type} of ${sent.client_id}: this registration has ended`);
      if (sent.grant_type === 'refresh_token') {
        if (sent.refresh_token !== client.refresh) return refuse('a refresh token used twice');
        state.refreshes++;
        return tokens(sent.client_id, client.scope);
      }
      const asked = [...signIns.values()].find((one) => one.code !== undefined && one.code === sent.code && one.issued === sent.client_id);
      if (!asked || crypto.createHash('sha256').update(sent.code_verifier).digest('base64url') !== asked.code_challenge) return refuse('code');
      asked.code = undefined;
      return tokens(sent.client_id, asked.scope, asked.nonce);
    }
    if (url.pathname === '/.well-known/jwks.json') return json({ keys: [{ ...publicKey.export({ format: 'jwk' }), kid: 'witness', use: 'sig', alg: 'RS256' }] });
    if (![...clients.values()].some((client) => !client.ended && req.headers.authorization === `Bearer ${client.access}`)) { state.refused.push('request'); return json({ error: { message: 'no session' } }, 401); }
    if (url.pathname === '/v1/models') return json({ models: [{ visibility: 'list', slug: 'witness-model', display_name: 'witness-model', context_window: 200000 }] });
    if (url.pathname === '/v1/responses' && req.method === 'POST') {
      const reply = `Answer to ${(body.match(/question-[a-z]+/g) ?? ['nothing']).at(-1)}.`, id = `msg_${pad(6)}`;
      const output = [{ id, type: 'message', role: 'assistant', status: 'completed', content: [{ type: 'output_text', text: reply, annotations: [] }] }];
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      for (const event of [{ type: 'response.output_text.delta', item_id: id, content_index: 0, delta: reply },
        { type: 'response.completed', response: { id: `resp_${pad(6)}`, status: 'completed', output, usage: { input_tokens: 10, output_tokens: 5, total_tokens: 15 } } }]) res.write(`data: ${JSON.stringify(event)}\n\n`);
      return res.end('data: [DONE]\n\n');
    }
    says(`OpenAI does not serve ${req.method} ${url.host}${url.pathname}`);
    return json({ error: { message: 'the witness does not serve this' } }, 404);
  });
  // Safari obeys the Mac's proxy setting and not the hosts file; the proxy sends OpenAI's two names here.
  const proxy = http.createServer((_, res) => { res.writeHead(501); res.end(); });
  proxy.on('connect', (req, socket, head) => {
    const [host, port] = req.url.split(':');
    const on = net.connect(Number(port), host === 'auth.openai.com' || host === 'api.openai.com' ? '127.0.0.1' : host, () => { socket.write('HTTP/1.1 200 Connection Established\r\n\r\n'); on.write(head); on.pipe(socket); socket.pipe(on); });
    on.on('error', () => socket.destroy());
    socket.on('error', () => on.destroy());
  });
  const listen = (on, port, address) => new Promise((resolve, reject) => { on.once('error', reject); on.listen(port, address, resolve); });
  await listen(server, 443, '::');
  await listen(proxy, 8443, '127.0.0.1');
  return Object.assign(state, { close: () => { server.close(); proxy.close(); } });
}

// Linux: the browser the app opens only notes the address.
function notingBrowser(dir) {
  const bin = path.join(dir, 'browser'), opened = path.join(dir, 'opened.txt');
  fs.mkdirSync(bin, { recursive: true });
  fs.writeFileSync(path.join(bin, 'xdg-open'), `#!/bin/sh\nprintf '%s\\n' "$1" >>'${opened}'\n`, { mode: 0o755 });
  process.env.PATH = `${bin}:${process.env.PATH}`;
  return () => fs.existsSync(opened) ? fs.readFileSync(opened, 'utf8').split('\n').filter(Boolean) : [];
}

export async function lookEmail(ctx) {
  const { page, shot, restartApp } = ctx;
  const says = (what) => console.log(`look: ${what}`);
  const seen = {};
  const see = async (what, locator, ms = 30000) => { seen[what] = await locator.first().waitFor({ timeout: ms }).then(() => true, () => false); says(`${seen[what] ? 'yes' : 'NO '} ${what}`); };
  const openai = await fakeOpenAI(process.env.WITNESS_FAKE_OPENAI, says);
  const noted = process.platform === 'linux' ? notingBrowser(path.dirname(ctx.mockLog)) : () => openai.opened;
  const person = await page.context().browser().newContext({ ignoreHTTPSErrors: true });
  let signedIn = 0;
  // The person allows the sign-in on the page the app opened.
  const signIn = async () => {
    await untilTrue(() => noted().length === signedIn + 1, 60000, 'the app opens the sign-in page');
    signedIn++;
    const tab = await person.newPage();
    await tab.goto(noted().at(-1));
    await tab.screenshot({ path: path.join(path.dirname(ctx.mockLog), `browser-sign-in-${signedIn}.png`) });
    await tab.getByRole('button', { name: 'Allow' }).click();
    await tab.getByText('You may return to Gormlin.').waitFor({ timeout: 30000 });
    await tab.close();
  };
  const account = page.locator('.providerAccounts__account').filter({ hasText: 'ChatGPT' });
  const again = account.getByRole('button', { name: 'Continue with ChatGPT', exact: true });
  const openAccount = async () => {
    await page.getByRole('tab', { name: 'Admin', exact: true }).first().click();
    await page.locator('#admin-section-providers').click();
    await account.first().waitFor({ timeout: 30000 });
    await sleep(1500);
    if (!await again.isVisible()) await account.locator('summary').first().click();
    await account.first().scrollIntoViewIfNeeded();
  };
  const ask = async (word, what) => {
    await page.getByRole('tab', { name: 'Chat', exact: true }).first().click();
    await sendPrompt(ctx, `question-${word}`);
    await see(what, page.getByText(`Answer to question-${word}.`));
    await sleep(1500);
  };
  const signInAgain = async (who) => {
    openai.person = who; openai.lifetime = 86400;
    await openAccount();
    await again.click();
    await signIn();
    await see(`signed in again as ${who.email}`, account.getByText('Signed in to ChatGPT. This account keeps its chats, settings and usage.'));
    await see(`the account shows ${who.email}`, account.getByText(who.email));
    await see(`the account line says ready right after signing in as ${who.email}`, account.locator('.providerAccounts__readiness').filter({ hasText: /^Ready/ }), 15000);
    seen[`nothing on the account asks for attention as ${who.email}`] = await account.getByText(/Needs attention|ended this account/).count() === 0;
    says(`accounts in the list: ${await account.count()}; the account says: "${(await account.first().innerText()).replace(/\s+/g, ' ').slice(0, 400)}"`);
  };

  await restartApp((root) => fs.rmSync(root, { recursive: true, force: true }));
  await setupWalk(ctx, 'setup', { start: async () => {
    await page.locator('#setup-provider-route').selectOption('openai-chatgpt');
    await page.locator('.onboarding__continue').click();
    await signIn();
    await page.locator('#setup-model').waitFor({ timeout: 60000 });
  } });
  await ask('one', 'the first message is answered');
  await shot('chat-first-answer');
  await openAccount();
  await see('the account shows the old email', account.getByText(OLD.email));
  await shot('account-ready-old-email');

  // The email changes while the sign-in lives on: the next refresh brings it.
  openai.person = MOVED;
  await sleep(2000);
  const refreshes = openai.refreshes;
  await ask('two', 'a message after the email changed is answered');
  seen['the token was refreshed for it'] = openai.refreshes > refreshes;
  await shot('chat-answer-after-refresh');
  await openAccount();
  await see('the refresh brought the changed email', account.getByText(MOVED.email));
  await shot('account-email-after-refresh');

  // OpenAI ends the old registration: every old token is refused.
  openai.endAll();
  await page.getByRole('tab', { name: 'Chat', exact: true }).first().click();
  await sendPrompt(ctx, 'question-three');
  await see('the chat says to sign in again', page.getByText(/Sign in again/));
  await sleep(1500);
  await shot('chat-says-sign-in-again');
  await openAccount();
  await account.getByRole('button', { name: 'Refresh models', exact: true }).click();
  await see('Refresh models says to sign in again', account.locator('.providerAccounts__models').getByText(/Sign in again/));
  await see('the account line says to sign in again', account.locator('.providerAccounts__readiness').getByText(/Sign in again/));
  await shot('account-says-sign-in-again');

  await signInAgain(OTHER);
  await shot('account-other-person');
  await ask('four', 'the old chat is answered with another user id and email');
  seen['the first answer is still in the chat'] = await page.getByText('Answer to question-one.').count() > 0;
  await shot('chat-answer-other-person');

  await signInAgain(NEW);
  await shot('account-new-email');
  await ask('five', 'the old chat is answered after signing in with a new email');
  await shot('chat-answer-after-new-email');
  await openAccount();
  seen['there is still one ChatGPT account'] = await account.count() === 1;

  await restartApp();
  await ask('six', 'a message is answered after a restart');
  await shot('chat-answer-after-restart');
  await person.close(); openai.close();
  for (const [what, ok] of Object.entries(seen)) says(`${ok ? 'yes' : 'NO '} ${what}`);
  ctx.results.push({ name: 'look-email', ...seen });
  requireAll('look-email', seen);
}
