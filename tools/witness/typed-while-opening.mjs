// typed-while-opening: a person types into the message box while Gormlin is still opening on a slow connection. The box
// has to stay the one they type in, with their text and their cursor, when the chat is there, and Send then sends it.
import { composer, chosenModel } from './first-day.mjs';
import { mono } from './lib.mjs';
import { requireAll, untilTrue } from './scenarios.mjs';

const SLOW_MS = 2500; // how late each answer of the host reaches the page

export async function typedWhileOpening(ctx) {
  const slow = await (await ctx.page.context().browser().newContext({ viewport: { width: 1440, height: 900 } })).newPage();
  await slow.routeWebSocket(/\/lan\/ws/, (ws) => {
    const host = ws.connectToServer();
    host.onMessage((message) => setTimeout(() => ws.send(message), SLOW_MS));
  });
  const shot = async (label) => { await slow.screenshot({ path: ctx.mockLog.replace(/[^/]*$/, `typed-${label}.png`) }); console.log(`screenshot typed-${label}.png`); };
  const box = composer(slow);
  const text = async () => (await box.innerText()).trim();
  const known = () => chosenModel(slow).isVisible();
  await slow.goto(ctx.page.url());
  await box.waitFor({ timeout: 60000 });
  const from = mono();
  await box.click();
  await slow.keyboard.type('typed while it as opening', { delay: 60 });
  for (let i = 0; i < 'as opening'.length; i++) await slow.keyboard.press('ArrowLeft'); // back to where a letter is missing
  const early = !(await known());
  await shot('1-while-opening');
  await slow.keyboard.press('Enter');
  const stayed = await text();
  const earlyEnter = !(await known());
  await shot('2-enter-while-opening');
  await untilTrue(known, 90000, 'the chat and its model are there');
  console.log(`typed-while-opening: the chat was known ${Math.round(mono() - from)} ms after the first letter`);
  await shot('3-chat-known');
  const kept = await text();
  await slow.keyboard.type('w'); // no click: the cursor has to be where it was
  await shot('4-typed-on');
  const finished = await text();
  console.log(`typed-while-opening: after Enter=[${stayed}] when known=[${kept}] typed on=[${finished}]`);
  requireAll('typed-while-opening', {
    'the text was typed before the chat was known': early && earlyEnter,
    'Enter while opening keeps the text': stayed === 'typed while it as opening',
    'the text is in the box when the chat is known': kept === 'typed while it as opening',
    'the next letter lands where the cursor was': finished === 'typed while it was opening',
  });
  await slow.getByRole('button', { name: 'Send message', exact: true }).click();
  await slow.getByText('mock reply').last().waitFor({ timeout: 60000 });
  await shot('5-sent');
  requireAll('typed-while-opening', {
    'the message is in the chat': await slow.locator('.gormlinTranscript').getByText('typed while it was opening', { exact: true }).isVisible(),
    'the box is empty again': await text() === '',
  });
  await slow.context().close();
}
