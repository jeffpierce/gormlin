// First-run setup by a person who needs a long time, on a Mac with nothing set up (Jeff, Dec 27 2026: "so we never
// test what happens if it sits for a bit"). They pause on every page, change their mind, take most of an hour over the
// ChatGPT sign-in, mistype the password, close the browser tab, and close the lid on the way. Nothing may end, reset,
// lose what was typed or report an error, and at the end a message is answered. OpenAI is fake-openai.mjs.
//
// The lid is the app stopped (SIGSTOP) and let go again: its clocks have moved on when it wakes, as after a real sleep.
// The network going away and coming back, and the monotonic clock standing still, are not covered by that.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import { sleep } from './lib.mjs';
import { composer, setupWalk } from './first-day.mjs';
import { PERSON, startFakeOpenAI } from './fake-openai.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';

// The same walk can run with short minutes first, to find a mistake in the walk itself before an hour is spent on it.
const MINUTE = Number(process.env.WITNESS_MINUTE_MS ?? 60_000);
const key = (seconds) => ({ delay: seconds * MINUTE / 60, timeout: 0 });
const ANSWER = 'an answer for the slow person';

export async function slowPerson(ctx) {
  const { page, shot, restartApp, results, dataRoot } = ctx;
  const openai = await startFakeOpenAI({ dir: process.env.WITNESS_FAKE_OPENAI, reply: ANSWER, trace: (line) => console.log(`slow-person: OpenAI: ${line}`) });
  const seen = {};
  const started = Date.now();
  const say = (what) => console.log(`slow-person: ${((Date.now() - started) / MINUTE).toFixed(1)} min: ${what}`);
  // What the page says is wrong, in its own words. A place kept free for an error is not one.
  const errors = async () => (await page.locator('.setup__row--failed, [role=alert]').allTextContents()).map((text) => text.trim()).filter(Boolean);
  // The person looks at the page for a while; it must be the same page, without an error, when they look up.
  const pause = async (where, minutes) => {
    const title = page.locator('.onboarding h2').first();
    const before = await title.innerText();
    await sleep(minutes * MINUTE);
    await shot(`slow-${where.replace(/\W+/g, '-')}`);
    seen[`${where}: the same page after ${minutes} minutes`] = await title.innerText() === before;
    const wrong = await errors();
    seen[`${where}: no error`] = wrong.length === 0;
    say(wrong.length === 0 ? where : `${where}: the page says: ${wrong.join(' | ')}`);
  };
  const app = (signal) => execFileSync('pkill', [`-${signal}`, '-f', `MacOS/gormlin --data-root ${dataRoot} `]);

  await restartApp((root) => fs.rmSync(root, { recursive: true, force: true }));
  const service = page.locator('#setup-provider-route');
  const next = page.locator('.onboarding__continue');
  await service.waitFor({ timeout: 60000 });
  await pause('first page', 3);

  // Half an address, then a long look for the rest of it. Then another service after all.
  await service.selectOption('compat:custom');
  const address = page.getByPlaceholder('https://host.example/v1');
  await address.fill('http://half-typed');
  await page.getByPlaceholder('API key').fill('half-a-key');
  await pause('half typed', 3);
  seen['what was typed is still there'] = await address.inputValue() === 'http://half-typed' && await page.getByPlaceholder('API key').inputValue() === 'half-a-key';

  await service.selectOption('openai-chatgpt');
  await next.click();
  const cancel = page.getByRole('button', { name: 'Cancel connection', exact: true });
  await cancel.waitFor({ timeout: 30000 });
  await untilTrue(() => openai.seen.opened.length > 0, 60000, 'the browser opened the sign-in page');
  const waits = async (where) => { seen[`${where}: the sign-in still waits`] = await cancel.isVisible(); };
  const person = await page.context().browser().newContext({ ignoreHTTPSErrors: true });
  const open = async () => { const tab = await person.newPage(); await tab.goto(openai.seen.opened[0]); return tab; };
  const type = async (tab, password) => {
    await tab.getByLabel('Email').pressSequentially(PERSON.email, key(1.5));
    await tab.getByLabel('Password').pressSequentially(password, key(3));
    await tab.getByRole('button', { name: 'Continue' }).click();
  };
  let tab = await open();
  await pause('reading the sign-in page', 10);
  await waits('reading the sign-in page');
  await type(tab, 'wrong-password');
  await tab.getByText('Wrong email or password. Try again.').waitFor({ timeout: 10000 });
  await pause('after a wrong password', 6);
  await waits('after a wrong password');
  await tab.close();
  await pause('the browser tab closed', 5);
  await waits('the browser tab closed');

  app('STOP');
  try { await sleep(5 * MINUTE); } finally { app('CONT'); }
  say('the lid was closed for 5 minutes');
  await cancel.waitFor({ state: 'visible', timeout: 60000 });
  await pause('after the lid was closed', 1);
  await waits('after the lid was closed');

  tab = await open(); // the same page again, from the browser's history
  await type(tab, PERSON.password);
  await tab.getByLabel('Code').waitFor({ timeout: 10000 });
  await pause('looking for the code', 5);
  await waits('looking for the code');
  await tab.getByLabel('Code').pressSequentially(PERSON.code, key(5));
  await tab.getByRole('button', { name: 'Continue' }).click();
  await tab.getByText('You may return to Gormlin.').waitFor({ timeout: 30000 });

  await setupWalk(ctx, 'slow', {
    start: () => page.locator('#setup-model').waitFor({ timeout: 60000 }),
    pause: (where) => pause(where, 2),
  });
  seen['one sign-in was enough'] = openai.seen.exchanges === 1;
  await sendPrompt(ctx, 'witness hello from the slow person');
  seen['a message is answered through the ChatGPT account'] = await page.getByText(ANSWER).last().waitFor({ timeout: 60000 }).then(() => true, () => false);
  await shot('slow-answered');
  await restartApp();
  await composer(page).waitFor({ timeout: 60000 });
  await sendPrompt(ctx, 'witness hello after a restart');
  await untilTrue(() => openai.seen.answers >= 2, 60000, 'the saved sign-in is used after a restart').catch(() => {});
  seen['the saved sign-in still works after a restart'] = openai.seen.answers >= 2;
  await shot('slow-after-restart');
  await person.close();
  openai.close();
  for (const refused of new Set(openai.seen.refused)) console.log(`slow-person: OpenAI was also asked for: ${refused}`);
  for (const [what, ok] of Object.entries(seen)) console.log(`slow-person: ${ok ? 'yes' : 'NO '} ${what}`);
  results.push({ name: 'slow-person', ...seen });
  requireAll('slow-person', seen);
}