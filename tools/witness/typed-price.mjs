// A person connects a host whose model list states no price, and types one. The model menu shows that price; Usage & limits,
// opened straight after the model is chosen, offers the new account.
import { admin, connectModel } from './local-model.mjs';
import { requireAll, untilTrue } from './scenarios.mjs';

const PRICE = ['50000', '100000'];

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
  requireAll('typed-price', { 'the menu shows the typed price': priced, 'Usage & limits offers both accounts': offered, 'it shows no error': alerts.length === 0 });
}
