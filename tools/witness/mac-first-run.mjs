// Release proof on a hosted Mac without Ollama and without any account, in a fresh profile: the first page offers to install
// Ollama, the install started there ends with Ollama running, and a ChatGPT sign-in left open for longer than the old
// three-minute limit is still waiting.
import fs from 'node:fs';
import { sleep } from './lib.mjs';
import { requireAll } from './scenarios.mjs';

export async function macFirstRun({ page, shot, restartApp, results }) {
  const seen = {};
  await restartApp((root) => { fs.rmSync(root, { recursive: true, force: true }); });
  await page.getByRole('heading', { name: 'Ollama is not installed.', exact: true }).waitFor({ timeout: 60000 });
  seen['the first page says Ollama is not installed'] = true;
  await shot('first-page');
  await page.locator('#setup-provider-route').selectOption('openai-chatgpt');
  await page.locator('.onboarding__continue').click();
  const cancel = page.getByRole('button', { name: 'Cancel connection', exact: true });
  await cancel.waitFor({ timeout: 30000 });
  const opened = Date.now();
  await shot('chatgpt-waiting');
  await page.getByRole('button', { name: 'Install Ollama', exact: true }).click();
  await page.getByText('Downloading Ollama').first().waitFor({ timeout: 30000 });
  await shot('ollama-installing');
  await page.getByText('Ollama and the model for the search are in place.').waitFor({ timeout: 420000 });
  seen['Install Ollama ended with Ollama and the model in place'] = true;
  await shot('ollama-ready');
  while (Date.now() - opened < 210000) await sleep(1000);
  seen['a ChatGPT sign-in still waits after 3.5 minutes'] = await cancel.isVisible();
  await shot('chatgpt-still-waiting');
  await cancel.click();
  await cancel.waitFor({ state: 'detached', timeout: 30000 });
  await page.locator('#setup-provider-route').selectOption('ollama-local');
  seen['the installed Ollama can be chosen'] = await page.getByText('Ollama is running').waitFor({ timeout: 30000 }).then(() => true, () => false);
  await shot('ollama-chosen');
  for (const [what, ok] of Object.entries(seen)) console.log(`mac-first-run: ${ok ? 'yes' : 'NO '} ${what}`);
  results.push({ name: 'mac-first-run', ...seen });
  requireAll('mac-first-run', seen);
}
