import fs from 'node:fs';
import { sendPrompt, untilTrue, recordLine } from './scenarios.mjs';
import { sleep } from './lib.mjs';

const rows = ctx => fs.existsSync(ctx.mockLog) ? fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean).map(x => JSON.parse(x)) : [];
export async function phase1Queue(ctx) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, 'witness idle delivery probe');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && r.prompt?.startsWith('witness idle delivery probe')), 30000, 'idle request');
  await sleep(2000);
  await ctx.shot('w1-idle-delivered');
  console.log('W1 idle logs:', JSON.stringify(ctx.log.after(mark).filter(r => /conversation.send.hold|conversation.inbox.delivery/.test(r.msg || ''))));
  await sendPrompt(ctx, 'witness WITNESS_SLOW 25');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && /WITNESS_SLOW 25/.test(r.prompt)), 30000, 'slow request');
  await sendPrompt(ctx, 'witness queue takeback unique');
  await ctx.page.getByText(/Queued/).first().waitFor({timeout:10000});
  await ctx.shot('w1-queued');
  await sleep(2000);
  await ctx.page.getByLabel('Message', {exact:true}).focus();
  await ctx.page.keyboard.press('Escape');
  await ctx.shot('w1-escape');
  await sleep(27000);
  console.log('W1 queue mock rows:', JSON.stringify(rows(ctx).filter(r => /queue takeback unique/.test(r.prompt || ''))));
  console.log('W1 logs:', JSON.stringify(ctx.log.after(mark).filter(r => /conversation.send.hold|conversation.inbox|conversation.stop/.test(r.msg || ''))));
}

export async function phase1Stop(ctx) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, 'witness WITNESS_SLOW 30');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && /WITNESS_SLOW 30/.test(r.prompt)), 30000, 'slow request');
  await sendPrompt(ctx, 'witness stopped unique');
  await ctx.page.getByText(/Queued/).first().waitFor({timeout:10000});
  await ctx.shot('w2-queued');
  await ctx.page.getByRole('button', {name:'Stop current chat'}).click();
  await ctx.shot('w2-stopped');
  await sleep(3000);
  await sendPrompt(ctx, 'witness next request probe');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && r.prompt?.startsWith('witness next request probe')), 30000, 'next request');
  await ctx.shot('w2-next-request');
  console.log('W2 mock:', JSON.stringify(rows(ctx).filter(r => r.kind === 'chat' && /witness next request probe/.test(r.prompt || ''))));
  console.log('W2 logs:', JSON.stringify(ctx.log.after(mark).filter(r => /stopped|conversation.inbox|conversation.stop/.test(r.msg || ''))));
}

export async function phase1Fetch(ctx) {
  for (const [label, url] of [['plain','https://muxup.com/2026q1/per-query-energy-consumption-of-llms'], ['fixture',`http://127.0.0.1:${ctx.mock.port}/never-load`], ['challenge','https://www.merriam-webster.com/']]) {
    const mark = ctx.log.mark();
    await sendPrompt(ctx, `witness WITNESS_FETCH ${url}`);
    const result = await recordLine(ctx, mark, /web_fetch finished/, 45000);
    await ctx.shot(`w3-${label}`);
    console.log(`W3 ${label} result:`, JSON.stringify(result));
    console.log(`W3 ${label} mock:`, JSON.stringify(rows(ctx).filter(r => r.kind === 'tool-result').slice(-3)));
    if (!result) { await ctx.page.getByRole('button', {name:'Stop current chat'}).click().catch(() => {}); await sleep(3000); }
    else await sleep(2000);
  }
}

export async function phase1Checkpoint(ctx) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, 'witness history before summary');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && r.prompt?.startsWith('witness history before summary')), 30000, 'initial request');
  await sleep(2000);
  await sendPrompt(ctx, 'witness compact WITNESS_COMPACT');
  const committed = await recordLine(ctx, mark, /context_rollover\.committed_in_place/, 60000);
  if (!committed) throw new Error('checkpoint not committed');
  await ctx.shot('w4-checkpoint');
  await sendPrompt(ctx, 'witness after checkpoint');
  await untilTrue(() => rows(ctx).some(r => r.kind === 'chat' && r.prompt?.startsWith('witness after checkpoint')), 30000, 'post-checkpoint request');
  await sleep(1000);
  await ctx.shot('w4-after');
  console.log('W4 log:', JSON.stringify(ctx.log.after(mark).filter(r => /history|checkpoint|transcript/i.test(r.msg || ''))));
}
