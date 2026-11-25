// phone-retry: a phone whose connection is down shows Retry; pressing it reconnects, and the host log says who asked
// and why (ui event bridge.runtime.restart, who='Retry button'), sent once the new connection is ready.
import { sleep, mono } from './lib.mjs';

export async function phoneRetry(ctx) {
  const { page: first, log } = ctx;
  const phone = await (await first.context().browser().newContext()).newPage();
  await phone.setViewportSize({ width: 390, height: 844 });
  let blocked = false;
  const sockets = [];
  await phone.routeWebSocket(/\/lan\/ws/, (ws) => { if (blocked) { ws.close({ code: 1013, reason: 'witness: no network' }); return; } ws.connectToServer(); sockets.push(ws); });
  await phone.goto(first.url());
  await phone.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  await sleep(1500);
  blocked = true;
  sockets.at(-1).close({ code: 1013, reason: 'witness: link dropped' }); // and every reconnect is refused while blocked
  const retry = phone.getByRole('button', { name: 'Retry' });
  const shown = await retry.waitFor({ state: 'visible', timeout: 15000 }).then(() => true).catch(() => false);
  await phone.screenshot({ path: `${ctx.mockLog.replace(/[^/]*$/, '')}phone-retry-offline.png` });
  blocked = false;
  const mark = log.mark();
  const pressed = mono();
  if (shown) await retry.click();
  let line = null;
  const end = mono() + 20000;
  while (!line && mono() < end) { line = log.after(mark).find((r) => r.msg === 'bridge.runtime.restart') ?? null; if (!line) await sleep(200); }
  const result = {
    retry_shown_while_down: shown,
    restart_line: line ? `who=${line['ui.who']} cause=${line['ui.cause']} owner_id=${line['ui.owner_id']} sent_after_reconnect_ms=${line['ui.sent_after_reconnect_ms']}; seen ${Math.round(mono() - pressed)} ms after the press`
      : 'NO bridge.runtime.restart line within 20 s of the press',
  };
  ctx.results.push({ name: 'phone-retry', ...result });
  console.log('\n--- phone-retry ---');
  for (const [k, v] of Object.entries(result)) console.log(`phone-retry: ${k}=${v}`);
  await phone.close();
  if (!shown || !line) throw new Error('phone-retry: Retry not shown or no restart line; see lines above');
}
