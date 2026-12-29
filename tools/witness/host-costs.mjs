// What a message costs on a host the person added. Each model of the scripted host stands for one case: what the host says
// about its cache, and which prices are known. Every message has 10 tokens in and 5 out at $50,000 and $100,000 per million,
// so the whole of it is $1.00. A part without a known price is never counted at another one: the cost is then "at least"
// what is known, with the reason, under the message box, on the usage page, on the limit and after a restart.
import http from 'node:http';
import { admin } from './local-model.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';
import { sleep } from './lib.mjs';

const BASE = { prompt: '0.05', completion: '0.1' }; // dollars per token, as OpenRouter's list states them
const cache = (cached, written) => ({ prompt_tokens_details: { cached_tokens: cached, ...(written === undefined ? {} : { cache_write_tokens: written }) } });
const NO_CACHE = 'cached input has no price';
// The key says which account asks: its models, each with what its reply reports and what the usage page must say of it.
const ACCOUNTS = {
  'witness-typed': { kind: 'custom', models: {
    'case-no-cache': { usage: cache(0), says: ['$1.00', ''] },
    'case-cached': { usage: cache(4), says: ['at least $0.8000', NO_CACHE] },
    'case-silent': { usage: {}, says: ['at least $0.5000', 'did not say how much input came from its cache'] },
  } },
  'witness-third': { kind: 'custom', cachedPrice: '25000', models: { 'case-third-price': { usage: cache(4), says: ['$0.9000', ''] } } },
  'witness-list': { kind: 'openrouter', models: {
    'list-cached': { usage: cache(4), pricing: { ...BASE, input_cache_read: '0.025' }, says: ['$0.9000', ''] },
    'list-written': { usage: cache(2, 4), pricing: { ...BASE, input_cache_read: '0.025', input_cache_write: '0.0625' }, says: ['$1.00', ''] },
    'list-written-silent': { usage: cache(0), pricing: { ...BASE, input_cache_read: '0.025', input_cache_write: '0.0625' }, says: ['at least $0.5000', 'did not say how much it wrote to its cache'] },
    'list-long-request': { usage: cache(0), pricing: { ...BASE, overrides: [{ min_prompt_tokens: 8, prompt: '0.1', completion: '0.2' }] }, says: ['$2.00', ''] },
    'list-by-hour': { usage: cache(0), pricing: { ...BASE, overrides: [{ utc_start: 100, utc_end: 1500, prompt: '0.1', completion: '0.2' }] }, says: ['at least $0.00', 'the price depends on the time of day'] },
    'list-per-request': { usage: cache(0), pricing: { ...BASE, request: '0.1' }, says: ['at least $1.00', 'the provider also charges a price per request'] },
    'list-reasoning': { usage: { ...cache(0), completion_tokens_details: { reasoning_tokens: 3 } }, pricing: { ...BASE, internal_reasoning: '0.03' }, says: ['at least $0.5000', 'reasoning has a price of its own'] },
    'list-pictures': { usage: cache(0), pricing: { ...BASE, image_token: '0.1' }, says: ['at least $1.00', 'pictures have a price of their own'] },
  } },
};

// The host: it lists the models of the account whose key it gets, and answers each with that model's usage.
function startHost() {
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const models = ACCOUNTS[(req.headers.authorization ?? '').replace('Bearer ', '')]?.models ?? {};
      if (req.method === 'GET') {
        res.setHeader('content-type', 'application/json');
        return res.end(JSON.stringify({ object: 'list', data: Object.entries(models).map(([id, m]) => ({ id, object: 'model', ...(m.pricing ? { pricing: m.pricing } : {}) })) }));
      }
      const { model } = JSON.parse(Buffer.concat(chunks).toString('utf8'));
      const event = (choices, usage) => res.write(`data: ${JSON.stringify({ id: 'cost-1', object: 'chat.completion.chunk', created: 1, model, choices, ...(usage ? { usage } : {}) })}\n\n`);
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      event([{ index: 0, delta: { role: 'assistant', content: `reply of ${model}` } }]);
      event([{ index: 0, delta: {}, finish_reason: 'stop' }]);
      event([], { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15, ...models[model]?.usage });
      return res.end('data: [DONE]\n\n');
    });
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve(server)));
}

async function connect(ctx, port, key, account) {
  const { page } = ctx;
  await admin(page, 'Providers');
  await page.getByRole('button', { name: 'Add an OpenAI-compatible host', exact: true }).click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  await form.getByLabel('Host', { exact: true }).selectOption(account.kind);
  await form.getByLabel('Base URL').fill(`http://127.0.0.1:${port}/v1`);
  await form.getByLabel('Display name').fill(key);
  await form.getByLabel('API key').fill(key);
  if (account.kind === 'custom') {
    await form.locator('input[type=radio][value=operator]').check();
    await form.getByLabel('Input dollars per million tokens').fill('50000');
    await form.getByLabel('Output dollars per million tokens').fill('100000');
    const third = form.getByLabel('Dollars per million cached input tokens (optional)');
    if (account.cachedPrice && await third.count()) await third.fill(account.cachedPrice);
  } else await form.locator('input[type=radio][value=listing]').check();
  await form.getByLabel('Display name').scrollIntoViewIfNeeded();
  await ctx.shot(`connect-${key}`);
  await form.getByRole('button', { name: 'Connect', exact: true }).click();
  await form.getByText(/Connected\. \d+ models? found/).waitFor({ timeout: 30000 });
  await form.getByRole('button', { name: 'Done', exact: true }).click();
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
}

export async function hostCosts(ctx) {
  const { page } = ctx;
  const host = await startHost();
  const strip = () => page.locator('.usage-strip__detail');
  const stripText = async () => (await page.locator('.usage-strip__compactGap, .usage-strip__compactTotals').allInnerTexts()).reverse().join(', ').replace(/\s+/g, ' ');
  const seen = [];
  const send = async (model) => {
    await page.getByRole('button', { name: /^Selected model for next message|^Message model/ }).click();
    const row = page.locator('.gormlinComposer__modelChoice', { hasText: model }).filter({ hasNotText: `${model}-` }).first();
    await row.scrollIntoViewIfNeeded();
    const facts = (await row.innerText()).replace(/\s+/g, ' ');
    await row.click();
    const count = await page.getByText(`reply of ${model}`, { exact: true }).count();
    await sendPrompt(ctx, `a message to ${model}`);
    await untilTrue(async () => await page.getByText(`reply of ${model}`, { exact: true }).count() > count, 60000, `the reply of ${model}`);
    await page.getByRole('button', { name: 'Stop current chat' }).waitFor({ state: 'hidden', timeout: 30000 });
    await sleep(2500); // the usage push and the read it causes
    seen.push(`${model}: menu "${facts}"; under the message box "${await stripText()}"`);
  };
  try {
    for (const [key, account] of Object.entries(ACCOUNTS)) {
      await connect(ctx, host.address().port, key, account);
      for (const model of Object.keys(account.models)) {
        await send(model);
        if (key !== 'witness-list') await ctx.shot(model);
      }
    }
    await strip().hover();
    await sleep(800);
    await ctx.shot('line-and-tooltip');
    const tooltip = await page.getByRole('tooltip').first().innerText().catch(() => '');
    const beforeRestart = await stripText();

    // The usage page, one line per model.
    await page.getByRole('button', { name: /^Usage detail/ }).click();
    const panel = page.getByRole('region', { name: 'Published price estimates for full selected window' });
    await panel.waitFor({ timeout: 30000 });
    await sleep(800); // the dialog fades in
    await ctx.shot('usage-page-top');
    await page.locator('#usage-provider').scrollIntoViewIfNeeded();
    await ctx.shot('usage-page-providers');
    await panel.scrollIntoViewIfNeeded();
    await ctx.shot('usage-page-models');
    const lines = await panel.locator('li').allInnerTexts();
    const history = page.locator('.usageHistory');
    await history.first().scrollIntoViewIfNeeded();
    await sleep(1000);
    await ctx.shot('usage-page-history');
    const historyText = await history.first().locator('p').first().innerText();
    await page.keyboard.press('Escape');

    // A money limit on the model whose host says nothing: the limit says what is missing, and the next message still goes out.
    await admin(page, 'Usage & limits');
    const limits = page.getByRole('region', { name: 'Policy limits administration' });
    const models = limits.getByLabel('Route and model');
    const optionOf = () => models.locator('option').evaluateAll((list) => list.find((o) => o.textContent.includes('case-silent'))?.value);
    if (!await untilTrue(optionOf, 15000, 'the model in the limits form').then(() => true, () => false)) {
      await page.getByRole('tab', { name: 'Chat', exact: true }).click();
      await admin(page, 'Usage & limits');
      await untilTrue(optionOf, 60000, 'the model in the limits form');
    }
    await models.selectOption(await optionOf());
    await limits.getByLabel('Estimated API cost ceiling').fill('100');
    await limits.getByLabel('Currency').fill('USD');
    await limits.getByLabel('UTC start').fill('2020-01-01T00:00:00');
    await limits.getByLabel('UTC end').fill('2090-01-01T00:00:00');
    await limits.getByLabel('Enabled').check();
    await limits.getByRole('button', { name: 'Save estimated-money limit' }).click();
    await limits.getByText('Saved.', { exact: true }).waitFor({ timeout: 30000 });
    const measured = limits.locator('.requestPolicy__counts', { hasText: 'Estimated API cost' });
    if (!await measured.waitFor({ timeout: 10000 }).then(() => true, () => false)) await limits.getByRole('button', { name: 'Refresh estimated API cost' }).click();
    await measured.waitFor({ timeout: 10000 });
    await measured.scrollIntoViewIfNeeded();
    await ctx.shot('limit');
    const limitText = (await measured.innerText()).replace(/\s+/g, ' ');
    await page.getByRole('tab', { name: 'Chat', exact: true }).click();
    await send('case-silent');
    await ctx.shot('sent-under-the-limit');

    await ctx.restartApp();
    await untilTrue(async () => await strip().isVisible(), 30000, 'the line under the message box after the restart');
    await sleep(2500);
    await ctx.shot('after-restart');
    const afterRestart = await stripText();
    await admin(page, 'Alerts & Ceilings');
    const lane = page.getByRole('button', { name: /^witness-typed/ });
    await lane.click({ timeout: 15000 });
    const row = page.locator('.alertsCeilings__ceilingRow', { hasText: 'case-silent' }).filter({ hasText: 'estimated API cost' }).first();
    await row.scrollIntoViewIfNeeded();
    await ctx.shot('ceilings');
    const ceiling = (await row.innerText()).replace(/\s+/g, ' ');

    console.log(['', '--- host-costs ---', ...seen, `tooltip: ${tooltip}`, 'usage page:', ...lines.map((l) => `  ${l.replace(/\s+/g, ' ')}`), `history: ${historyText}`,
      `limit: ${limitText}`, `before the restart: ${beforeRestart}`, `after it: ${afterRestart}`, `ceilings page: ${ceiling}`].join('\n'));
    // The third price is in the form of an account that is there already.
    await admin(page, 'Providers');
    await page.locator('summary', { hasText: 'witness-third' }).first().click();
    const facts = page.getByRole('region', { name: 'witness-third host details' });
    await facts.getByRole('button', { name: 'Set price' }).click();
    await facts.getByRole('form').scrollIntoViewIfNeeded();
    await ctx.shot('set-price');
    const cases = Object.values(ACCOUNTS).flatMap((account) => Object.entries(account.models));
    requireAll('host-costs', {
      ...Object.fromEntries(cases.map(([model, { says: [amount, reason] }]) => [`${model} costs ${amount} ${reason}`,
        lines.some((l) => l.includes(` ${model} `) && l.includes(`: ${amount}`) && (reason ? l.includes(reason) : !l.includes('missing')))])),
      'the limit says what is missing and that requests go out': limitText.includes('at least 0.5 USD') && /did not say how much input came from its cache.*Requests still go out/.test(limitText),
      'the line says at least after a restart, with a reason': /at least \$\d/.test(afterRestart) && afterRestart.includes(NO_CACHE),
      'the ceilings page says the same, for both messages': /at least \$1\.00.*Some costs are missing\. Requests still go out/.test(ceiling),
    });
  } finally { host.close(); }
}
