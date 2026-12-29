// A look, not for the repository: what a message costs on the five vendors, by their own API address. The machine's hosts
// file points those addresses at this scripted host; the price pages are the real ones (Mistral's are copies the job
// fetched just before, so that the walk can take one sentence away). The walk moves the machine's clock.
import https from 'node:https';
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { admin } from './local-model.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';
import { sleep } from './lib.mjs';

const TLS = process.env.VENDOR_TLS, COPIES = process.env.VENDOR_COPIES;
const usage = (inp, out, cached, reasoning) => ({ prompt_tokens: inp, completion_tokens: out, total_tokens: inp + out + (reasoning ?? 0),
  ...(cached === undefined ? {} : { prompt_tokens_details: { cached_tokens: cached } }),
  ...(reasoning === undefined ? {} : { completion_tokens_details: { reasoning_tokens: reasoning } }) });
const M = 1_000_000;
const VENDORS = {
  DeepSeek: { url: 'https://api.deepseek.com', models: {
    'deepseek-flash': { usage: usage(M, M / 2, 400_000), says: ['$0.3912', ''] },
    'deepseek-v4-flash': { usage: usage(M, M / 2, 400_000), says: ['$0.3912', ''] },
    'deepseek-v4-pro': { usage: usage(M, M / 2, 400_000), says: ['at least $1.39', 'at this hour DeepSeek charges double, except on Chinese holidays'], at: '02:00:00' },
    'deepseek-v4-flash-vision-exp': { usage: usage(M, M / 2, 400_000), says: ['at least $0.3912', 'does not say which time counts'], at: '03:59:52', wait: 14_000 },
  } },
  Mistral: { url: 'https://api.mistral.ai/v1', models: {
    'mistral-small-latest': { usage: usage(M, M / 2, 400_000), says: ['$0.3960', ''] },
    'mistral-large-4': { usage: usage(M, M / 2), says: ['$1.75', ''] },
    'mistral-5-flash': { usage: usage(M, M / 2, 400_000), says: ['$0.4360', ''] },
  } },
  xAI: { url: 'https://api.x.ai/v1', models: {
    'grok-4.7': { usage: usage(100_000, 9_000, 50_000, 91_000), says: ['$0.7250', ''] },
    'grok-4.5': { usage: usage(300_000, 50_000, 100_000, 50_000), says: ['$2.06', ''] },
    'grok-4.3': { usage: usage(100_000, 100_000, 0), says: ['at least $0.3750', 'did not report the reasoning'] },
  } },
  Groq: { url: 'https://api.groq.com/openai/v1', models: {
    'openai/gpt-oss-120b': { usage: usage(M, M / 2, 400_000), says: ['$0.6210', ''] },
    'qwen/qwen3.8-27b': { usage: usage(M, M / 2), says: ['$2.80', ''] },
    'openai/gpt-oss-20b': { usage: usage(M, M / 2), says: ['at least $0.1800', 'did not say how much input came from its cache'] },
  } },
  Together: { url: 'https://api.together.ai/v1', models: {
    'zai-org/GLM-5.3-Flash': { usage: usage(M, M / 2, 400_000), says: ['$0.3520', ''] },
    'Qwen/Qwen3.5-9B': { usage: usage(M, M / 2), says: ['$0.2950', ''] },
    'moonshotai/Kimi-K3': { usage: usage(M, M / 2), says: ['at least $7.50', 'did not say how much input came from its cache'] },
    'Prism-ML/Ternary-Bonsai-27B': { usage: usage(M, M / 2), says: ['$0.00', ''] },
  } },
};
// After Mistral's page about its cache no longer says the two sentences.
const LATER = {
  'ministral-8b-latest': { usage: usage(M, M / 2, 400_000), says: ['at least $0.1650', 'cached input has no price'] },
  'mistral-5-nano': { usage: usage(M, M / 2), says: ['at least $0.1500', 'did not say how much input came from its cache'] },
};
let docs = 'as published'; // or 'down', or 'without the sentences'

function startHost() {
  const server = https.createServer({ key: fs.readFileSync(`${TLS}/leaf.key`), cert: fs.readFileSync(`${TLS}/leaf.crt`) }, (req, res) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      if (req.headers.host === 'docs.mistral.ai') {
        const file = path.join(COPIES, path.normalize(req.url));
        if (docs === 'down' || !fs.existsSync(file)) { res.writeHead(503); return res.end(); }
        let text = fs.readFileSync(file, 'utf8');
        if (docs === 'without the sentences') text = text.replace('Cached prompt tokens are billed at 10% of', 'Cached prompt tokens are cheaper than').replace('`cached_tokens` is `0` or omitted', '`cached_tokens` is not useful');
        res.writeHead(200, { 'content-type': 'text/markdown; charset=UTF-8' });
        return res.end(text);
      }
      const [name, vendor] = Object.entries(VENDORS).find(([, v]) => new URL(v.url).host === req.headers.host) ?? [];
      const models = { ...vendor?.models, ...(name === 'Mistral' ? LATER : {}) };
      if (req.method === 'GET') {
        res.setHeader('content-type', 'application/json');
        return res.end(JSON.stringify({ object: 'list', data: Object.keys(models).map((id) => ({ id, object: 'model' })) }));
      }
      const { model } = JSON.parse(Buffer.concat(chunks).toString('utf8'));
      const event = (choices, u) => res.write(`data: ${JSON.stringify({ id: 'cost-1', object: 'chat.completion.chunk', created: 1, model, choices, ...(u ? { usage: u } : {}) })}\n\n`);
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      event([{ index: 0, delta: { role: 'assistant', content: `reply of ${model}` } }]);
      setTimeout(() => {
        event([{ index: 0, delta: {}, finish_reason: 'stop' }]);
        event([], models[model].usage);
        res.end('data: [DONE]\n\n');
      }, models[model].wait ?? 0);
    });
  });
  return new Promise((resolve) => server.listen(443, '127.0.0.1', () => resolve(server)));
}

const clock = (time) => execFileSync('sudo', ['date', '-u', '-s', `${process.env.VENDOR_DAY} ${time}`]);

export async function hostCosts(ctx) {
  const { page } = ctx;
  const host = await startHost();
  const seen = [];
  const newChat = async () => {
    await page.getByRole('tab', { name: 'Chat', exact: true }).first().click();
    await page.locator('[data-session-picker]').click();
    await page.locator('.conversationWorkflowControls__actions').getByRole('button', { name: 'New conversation' }).click();
    await sleep(2500);
  };
  const connect = async (name, vendor) => {
    await admin(page, 'Providers');
    await page.getByRole('button', { name: 'Add an OpenAI-compatible host', exact: true }).click();
    const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
    await form.getByLabel('Host', { exact: true }).selectOption('custom');
    await form.getByLabel('Display name').fill(name);
    await form.getByLabel('Base URL').fill(vendor.url);
    await form.getByLabel('API key').fill(`key-${name}`);
    await form.getByLabel('Display name').scrollIntoViewIfNeeded();
    await ctx.shot(`connect-${name}`);
    const published = form.locator('input[type=radio][value=published]');
    if (!await published.count()) { seen.push(`${name}: the form offers no published prices`); await form.getByRole('button', { name: 'Close', exact: true }).click(); return false; }
    seen.push(`${name}: published prices offered, chosen from the start: ${await published.isChecked()}`);
    await form.getByRole('button', { name: 'Connect', exact: true }).click();
    await form.getByText(/Connected\. [1-9]\d* models? found/).waitFor({ timeout: 30000 });
    await form.getByRole('button', { name: 'Done', exact: true }).click();
    return true;
  };
  const send = async (model, c) => {
    if (c.at) clock(c.at);
    await newChat();
    await page.getByRole('button', { name: /^Selected model for next message|^Message model/ }).click();
    const row = page.locator('.gormlinComposer__modelChoice', { hasText: model }).filter({ hasNotText: `${model}-` }).first();
    await row.scrollIntoViewIfNeeded();
    const facts = (await row.innerText()).replace(/\s+/g, ' ');
    if (c.at || model === 'grok-4.7') await ctx.shot(`menu-${model.replace(/\W/g, '-')}`);
    await row.click();
    if (c.wait) clock(c.at); // the menu took some seconds; the request itself has to run over the hour
    await sendPrompt(ctx, `a message to ${model}`);
    await page.getByText(`reply of ${model}`, { exact: true }).first().waitFor({ timeout: 60000 });
    await page.getByRole('button', { name: 'Stop current chat' }).waitFor({ state: 'hidden', timeout: 60000 });
    await sleep(2500);
    seen.push(`${model}: menu "${facts}"`);
  };
  const usageLines = async (shot) => {
    await page.getByRole('button', { name: /^Usage detail/ }).click();
    const panel = page.getByRole('region', { name: 'Published price estimates for full selected window' });
    await panel.waitFor({ timeout: 30000 });
    await sleep(1500);
    await panel.scrollIntoViewIfNeeded();
    await ctx.shot(shot);
    const lines = (await panel.locator('li').allInnerTexts()).map((l) => l.replace(/\s+/g, ' '));
    await page.locator('.usageHistory').first().scrollIntoViewIfNeeded();
    await ctx.shot(`${shot}-history`);
    await page.keyboard.press('Escape');
    return lines;
  };
  const card = async (name, shot, refresh) => {
    await admin(page, 'Usage & limits');
    const box = page.locator('.pricing__sources article').filter({ has: page.getByRole('heading', { name, exact: true }) });
    await box.waitFor({ timeout: 30000 });
    if (refresh) {
      await box.getByRole('button', { name: 'Refresh official source' }).click();
      await sleep(1000);
      await box.getByRole('button', { name: 'Refresh official source', disabled: false }).waitFor({ timeout: 60000 });
      await sleep(1000);
    }
    await box.scrollIntoViewIfNeeded();
    await ctx.shot(shot);
    return (await box.innerText()).replace(/\s+/g, ' ');
  };
  try {
    let offered = true;
    for (const [name, vendor] of Object.entries(VENDORS)) offered = await connect(name, vendor) && offered;
    if (!offered) { console.log(['', '--- vendor prices ---', ...seen].join('\n')); requireAll('vendor-prices', { 'published prices are offered': false }); }
    const cards = [];
    for (const name of ['DeepSeek', 'Mistral', 'xAI', 'Groq', 'Together AI']) cards.push(await card(name, `card-${name.replace(' ', '-')}`, name === 'Mistral')); // its copies are served only since this walk began
    // DeepSeek's rows, with the hours.
    const history = page.getByRole('region', { name: 'DeepSeek retained pricing snapshots' });
    await history.locator('input[type=radio]').first().check().catch(() => {});
    await sleep(1500);
    const rows = history.locator('.pricing__rates > summary').first();
    if (await rows.count()) { await rows.click(); await rows.scrollIntoViewIfNeeded(); }
    await ctx.shot('deepseek-rows');

    for (const vendor of Object.values(VENDORS)) for (const [model, c] of Object.entries(vendor.models)) await send(model, c);
    await page.locator('.usage-strip__detail').hover();
    await sleep(800);
    await ctx.shot('line-and-tooltip');
    const lines = await usageLines('usage-page');

    docs = 'down';
    const down = await card('Mistral', 'card-mistral-down', true);
    docs = 'without the sentences';
    const without = await card('Mistral', 'card-mistral-without-the-sentences', true);
    for (const [model, c] of Object.entries(LATER)) await send(model, c);
    const later = await usageLines('usage-page-later');
    // An account that is there already is offered the page too, and says so.
    await admin(page, 'Providers');
    await page.locator('summary', { hasText: 'DeepSeek' }).first().click();
    const facts = page.getByRole('region', { name: 'DeepSeek host details' });
    await facts.getByRole('button', { name: 'Set price' }).click();
    await facts.getByRole('form').scrollIntoViewIfNeeded();
    await ctx.shot('set-price');

    console.log(['', '--- vendor prices ---', ...seen, 'cards:', ...cards.map((c) => `  ${c}`), 'usage page:', ...lines.map((l) => `  ${l}`),
      `Mistral, its pages down: ${down}`, `Mistral, without the sentences: ${without}`, 'usage page after that:', ...later.filter((l) => /inistral|mistral/.test(l)).map((l) => `  ${l}`)].join('\n'));
    const holds = (list, [model, { says: [amount, reason] }]) => [`${model} costs ${amount} ${reason}`,
      list.some((l) => l.includes(` ${model} `) && l.includes(`: ${amount}`) && (reason ? l.includes(reason) : !l.includes('missing')))];
    requireAll('vendor-prices', {
      ...Object.fromEntries(Object.values(VENDORS).flatMap((v) => Object.entries(v.models)).map((e) => holds(lines, e))),
      ...Object.fromEntries(Object.entries(LATER).map((e) => holds(later, e))),
      'the menu says at least in the peak hours only': seen.some((l) => /^deepseek-v4-pro: .*at least \$0\.66 in/.test(l)) && !seen.some((l) => /^deepseek-(v4-)?flash: .*at least/.test(l)),
      'a page that is down leaves the last prices, dated': /refresh_failed/.test(down) && !/Last successful snapshot unavailable/.test(down),
      'the card names the sentences relied on': /Also relied on/.test(cards[1]) && !/Also relied on/.test(without),
    });
  } finally { host.close(); host.closeAllConnections(); }
}
