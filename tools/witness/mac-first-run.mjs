// Release proof on a hosted Mac without Ollama and without any account, in fresh profiles. First as a person does it: Install
// Ollama, connect an AI service while it installs, and go on to the end of setup. Then again from nothing: a ChatGPT sign-in
// left open for longer than the old three-minute limit is still waiting, and the installed Ollama can be chosen.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { requireAll } from './scenarios.mjs';

const inPlace = 'Ollama and the model for the search are in place.';
const wipe = (root) => {
  for (const dir of [root, path.join(os.homedir(), 'Applications', 'Ollama.app'), path.join(os.homedir(), '.ollama')]) fs.rmSync(dir, { recursive: true, force: true });
};

// The install ends in one of two ways, and a failed one says so on the page: stop there, not at the limit.
async function installEnds(page) {
  const failed = page.locator('.setup__row--failed').first();
  await page.getByText(inPlace).or(failed).first().waitFor({ timeout: 420000 });
  if (await failed.isVisible()) throw new Error(`the page says: ${await failed.innerText()}`);
}

export async function macFirstRun({ page, mock, shot, restartApp, results }) {
  const seen = {};
  const notInstalled = page.getByRole('heading', { name: 'Ollama is not installed.', exact: true });
  const install = page.getByRole('button', { name: 'Install Ollama', exact: true });
  const service = page.locator('#setup-provider-route');
  const next = page.locator('.onboarding__continue');

  await restartApp(wipe);
  await notInstalled.waitFor({ timeout: 60000 });
  await install.click();
  await page.getByText('Downloading Ollama').first().waitFor({ timeout: 30000 });
  await service.selectOption('compat:custom');
  await page.getByPlaceholder('https://host.example/v1').fill(`http://127.0.0.1:${mock.port}/v1`);
  await page.locator('input[id$="-name"]').fill('Witness mock');
  await page.getByPlaceholder('API key').fill('witness-not-a-secret');
  await page.locator('input[type=radio][value=unpriced]').check();
  seen['the AI service is connected while Ollama is still installing'] = await page.getByText(inPlace).count() === 0;
  await next.click();
  await page.locator('#setup-model').waitFor({ timeout: 60000 });
  await shot('connected-while-installing');
  await next.click();
  await installEnds(page);
  seen['the install went on to its end beside it'] = await page.locator('.setup__row--failed').count() === 0;
  await shot('installed-beside-connecting');
  await next.click();
  await page.getByRole('button', { name: 'Decline', exact: true }).click({ timeout: 30000 });
  const open = page.getByRole('button', { name: 'Open Gormlin', exact: true });
  await open.waitFor({ timeout: 30000 });
  seen['the last page says Ollama and the model are in place'] = await page.getByText('Ollama and the model for finding them by meaning are in place.').isVisible();
  await shot('review-with-ollama');

  await restartApp(wipe);
  await notInstalled.waitFor({ timeout: 60000 });
  seen['the first page says Ollama is not installed'] = true;
  await shot('first-page');
  await service.selectOption('openai-chatgpt');
  await next.click();
  const cancel = page.getByRole('button', { name: 'Cancel connection', exact: true });
  await cancel.waitFor({ timeout: 30000 });
  const opened = Date.now();
  await shot('chatgpt-waiting');
  await install.click();
  await installEnds(page);
  seen['Install Ollama ended with Ollama and the model in place'] = true;
  await shot('ollama-ready');
  while (Date.now() - opened < 210000) await sleep(1000);
  seen['a ChatGPT sign-in still waits after 3.5 minutes'] = await cancel.isVisible();
  await shot('chatgpt-still-waiting');
  await cancel.click();
  await cancel.waitFor({ state: 'detached', timeout: 30000 });
  await shot('chatgpt-cancelled');
  await service.selectOption('ollama-local');
  seen['the installed Ollama can be chosen'] = await page.getByText('Ollama is running').waitFor({ timeout: 30000 }).then(() => true, () => false);
  await shot('ollama-chosen');
  for (const [what, ok] of Object.entries(seen)) console.log(`mac-first-run: ${ok ? 'yes' : 'NO '} ${what}`);
  results.push({ name: 'mac-first-run', ...seen });
  requireAll('mac-first-run', seen);
}
