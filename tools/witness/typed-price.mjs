// A person connects a host whose model list states no price, and types one. The model menu shows that price; Usage & limits,
// opened straight after the model is chosen, offers the new account; and a message sent to it is counted at the price.
import { admin, connectModel } from './local-model.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';

const PRICE = ['50000', '100000']; // a reply of the scripted model is 10 tokens in and 5 out: 1 dollar

export async function typedPrice(ctx) {
  const { page } = ctx;
  await connectModel(page, ctx.mock.port, 'custom', 'witness-priced-not-a-secret', PRICE); // one key connects one account
  const picker = page.getByRole('button', { name: /^Selected model for next message/ });
  const row = page.locator('.gormlinComposer__modelChoice', { hasText: 'connection 2' });
  await picker.click();
  const priced = await row.getByText('$50000 in / $100000 out per 1M').waitFor({ timeout: 15000 }).then(() => true, () => false);
  await ctx.shot('menu-with-price');
  console.log(`typed-price: the row says ${JSON.stringify(await row.innerText())}`);
  await row.click();
  await admin(page, 'Usage & limits');
  const limits = page.getByRole('region', { name: 'Policy limits administration' });
  const models = limits.getByLabel('Route and model');
  const offered = await untilTrue(async () => await models.locator('option').count() > 1, 15000, 'both accounts').then(() => true, () => false);
  await ctx.shot('limits-right-after');
  const alerts = await limits.getByRole('alert').allInnerTexts();
  console.log(`typed-price: limits offers ${JSON.stringify(await models.locator('option').allInnerTexts())}; alerts ${JSON.stringify(alerts)}`);
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  const cost = page.locator('.gormlinComposer__usageSlot');
  const before = await cost.innerText();
  await sendPrompt(ctx, 'a message with a price');
  await page.getByText('mock reply', { exact: true }).last().waitFor({ timeout: 60000 });
  const counted = await untilTrue(async () => /\$1\.00/.test(await cost.innerText()), 30000, 'the counted cost').then(() => true, () => false);
  await ctx.shot('cost-counted');
  console.log(`typed-price: cost before ${JSON.stringify(before)}, after ${JSON.stringify(await cost.innerText())}`);
  requireAll('typed-price', { 'the menu shows the typed price': priced, 'Usage & limits offers both accounts': offered, 'it shows no error': alerts.length === 0,
    'one message is counted as one dollar': counted });
}
