// p2a-chat-killer: gormlin_bugs:654 part 2 (PR #107) through the real chat controls, run once per build.
//   V1  ~30 turns in one chat, a saved summary from the Usage detail panel's "Summarize context" button, more turns,
//       then a WITNESS_RECALL send: the 'message: history read' receipt of every send (decision, floor_generation,
//       entries_read, head_generation) and the mock's recall reply, which names what the request carried.
//   V2  every next-request estimate receipt written during the run.
//   V3  "Branch from here" on the newest answer: the branch's visible messages against the source's, plus its first send.
//   V4  any 'missing history range filled' / 'history read again in full' line (the scenario cannot force one).
//   SIBLING  a send in another chat commits.
// Lines are selected by log position after a mark (lib.mjs); p2a-receipts.mjs re-reads every log segment afterwards.
import fs from 'node:fs';
import { sentTo, sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';

const TURNS = Number(process.env.P2A_TURNS || 30);
const AFTER = 3;
const HIST = ['time', 'level', 'msg', 'operation_id', 'command_id', 'conversation_id', 'decision', 'floor_generation', 'checkpoint_id',
  'checkpoint_covered_generation', 'requested_first_generation', 'requested_last_generation', 'cause', 'outcome', 'entries_read', 'entries',
  'head_generation', 'elapsed_ms'];
const pick = (r, keys = HIST) => r && Object.fromEntries(keys.filter((k) => k in r).map((k) => [k, r[k]]));
const mockRows = (ctx) => fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean).map((l) => { try { return JSON.parse(l); } catch { return {}; } });
const record = (ctx, name, value) => { ctx.results.push({ name, ...value }); console.log(`${name}: ${JSON.stringify(value)}`); };
const READ_LINES = /^(message: history read|message: history read again in full|message: missing history range filled|message: history snapshot ready|conversation transcript index read|conversation transcript read summary|message: context checkpoint projected)$/;

// One composer send, waited on until its own turn is committed (holly.mjs sendCommitted, plus the read receipts).
async function sendCommitted(ctx, prompt, timeout = 45000) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, prompt);
  let send, turn;
  await untilTrue(() => {
    const records = ctx.log.after(mark);
    send = sentTo(records);
    const delivery = records.find((r) => r.msg === 'conversation.inbox.delivery' && r.state === 'delivered' && r.item_id === send?.commandId);
    turn = delivery && records.find((r) => r.msg === 'unit.end' && r.unit_kind === 'message.turn' && r.operation_id === delivery.operation_id &&
      r.fields?.conversation_id === send.conversationId && r.outcome === 'completed' && r.effect_state === 'committed');
    return turn;
  }, timeout, `${prompt}: committed turn`).catch(() => {});
  const records = ctx.log.after(mark);
  const reads = records.filter((r) => READ_LINES.test(r.msg || '') && (!r.conversation_id || r.conversation_id === send?.conversationId));
  const history = reads.find((r) => r.msg === 'message: history read');
  return { prompt, send, turn, history, reads, mark };
}

const brief = (s) => ({ prompt: s.prompt, conversation_id: s.send?.conversationId, command_id: s.send?.commandId,
  turn: s.turn ? { operation_id: s.turn.operation_id, outcome: s.turn.outcome, effect_state: s.turn.effect_state, time: s.turn.time } : 'NOT COMMITTED',
  history: pick(s.history) || 'NO history read receipt' });

// The user-turn markers the visible transcript shows, in order (not the chat titles in the header).
async function visibleMarkers(ctx) {
  // The branch's own notice names the chat by its title ('Branch of witness p2a turn 01'); it is not a message.
  const textNow = (await ctx.page.locator('.gormlinTranscript:visible').last().innerText().catch(() => '')).replace(/Branch of witness p2a turn \d+/g, '');
  return [...textNow.matchAll(/witness p2a (turn|after) (\d+)/g)].map((m) => `${m[1]} ${m[2]}`);
}

export async function p2aChatKiller(ctx) {
  const start = ctx.log.mark();
  const sends = [];
  for (let i = 1; i <= TURNS; i++) {
    const s = await sendCommitted(ctx, `witness p2a turn ${String(i).padStart(2, '0')}`);
    sends.push(s);
    if (!s.turn) { record(ctx, 'V1 build-up', { failed_at: brief(s) }); throw new Error(`turn ${i} did not commit`); }
  }
  const convA = sends[0].send.conversationId;
  record(ctx, 'V1 before-summary', { conversation_id: convA, first: brief(sends[0]), last: brief(sends[TURNS - 1]) });
  await ctx.shot('V1-before-summary');

  // The saved summary, through the real control: Usage detail -> Context -> "Summarize context" (sends /compact summarize).
  const summaryMark = ctx.log.mark();
  await ctx.page.getByRole('button', { name: 'Usage detail' }).first().click();
  const summarize = ctx.page.getByRole('button', { name: 'Summarize context', exact: true });
  await summarize.waitFor({ timeout: 15000 });
  await ctx.shot('V1-context-panel');
  await summarize.click();
  let ended = null;
  await untilTrue(() => (ended = ctx.log.after(summaryMark).find((r) => r.msg === 'message: context compaction ended')), 120000, 'context compaction ended').catch(() => {});
  // V2: the meter's idle estimate on the saved summary (mock WITNESS_FAIL_AFTER_SUMMARY refuses the reply after it).
  let idle = [];
  await untilTrue(() => (idle = ctx.log.after(summaryMark).filter((r) => r.conversation_id === convA &&
    /^message: next-request estimate (parts|rejected)$/.test(r.msg || ''))).length > 0, 30000, 'idle estimate on chat A after the summary').catch(() => {});
  await sleep(3000);
  await ctx.shot('V1-summary-saved');
  record(ctx, 'V2 idle estimate after summary', { trigger: 'Summarize context; mock refuses the reply after the summary (WITNESS_FAIL_AFTER_SUMMARY=1)',
    lines: ctx.log.after(summaryMark).filter((r) => r.conversation_id === convA && /next-request estimate|^context meter|context count ordered|transcript index read/.test(r.msg || '')).slice(0, 14),
    refused: mockRows(ctx).filter((r) => r.kind === 'p2a-reply-refused').length });
  const summaryLines = ctx.log.after(summaryMark).filter((r) => /^message: (context compaction ended|context summary chunk completed)$/.test(r.msg || '') || r.msg === 'message: history read');
  record(ctx, 'V1 summary', { control: 'Usage detail > Summarize context', ended: ended ? pick(ended, [...HIST, 'covered_generation', 'checkpoint_id', 'summary_bytes', 'kind', 'source']) : 'NO context compaction ended line within 120 s',
    lines: summaryLines.map((r) => pick(r, [...HIST, 'covered_generation', 'summary_bytes'])),
    panel_note: await ctx.page.locator('.contextStatus').innerText().catch(() => '') });
  // The Usage detail view is modal (the composer is inert under it): close it as a person would.
  const composer = ctx.page.getByLabel('Message', { exact: true });
  const usable = () => composer.evaluate((el) => !el.closest('[inert]')).catch(() => false);
  for (const close of [() => ctx.page.keyboard.press('Escape'), () => ctx.page.mouse.click(40, 450)]) {
    if (await usable() && !(await summarize.isVisible().catch(() => false))) break;
    await close();
    await sleep(800);
  }
  if (!(await usable())) throw new Error('the Usage detail view did not close (composer still inert)');
  await sleep(500);

  for (let i = 1; i <= AFTER; i++) {
    const s = await sendCommitted(ctx, `witness p2a after ${String(i).padStart(2, '0')}`);
    sends.push(s);
    record(ctx, `V1 after-summary ${i}`, { ...brief(s), reads: s.reads.map((r) => pick(r, [...HIST, 'caller', 'site', 'reason', 'parsed', 'parsed_bytes', 'sidecar', 'covered_generation'])) });
  }
  const recall = await sendCommitted(ctx, 'witness p2a recall WITNESS_RECALL');
  await ctx.page.getByText(/recall summary=/).last().waitFor({ timeout: 15000 }).catch(() => {});
  const shown = await ctx.page.getByText(/recall summary=/).last().innerText().catch(() => 'NOT SHOWN');
  const mockRecall = mockRows(ctx).filter((r) => r.kind === 'recall').pop();
  await ctx.shot('V1-recall-reply');
  record(ctx, 'V1 recall', { ...brief(recall), reads: recall.reads.map((r) => pick(r, [...HIST, 'caller', 'site', 'reason', 'sidecar', 'covered_generation'])),
    reply_on_screen: shown, mock_recall: mockRecall });

  // V3: branch from the newest answer. "Branch from here" is drawn only on saved (baseline) messages, not on the
  // ones streamed in this page session (TranscriptMessageActions.tsx), so reopen the page first, as a person would.
  await ctx.page.reload();
  await ctx.page.getByLabel('Message', { exact: true }).waitFor({ timeout: 60000 });
  const branchButtons = ctx.page.getByRole('button', { name: /^Branch from this answer/ });
  await branchButtons.first().waitFor({ timeout: 30000 }).catch(() => {});
  await sleep(1500);
  const sourceMarkers = await visibleMarkers(ctx);
  await ctx.shot('V3-source-reopened');
  const count = await branchButtons.count();
  if (count === 0) throw new Error('no "Branch from this answer" button after reopening the chat');
  const branchButton = branchButtons.nth(count - 1);
  const label = await branchButton.getAttribute('aria-label').catch(() => null);
  const branchMark = ctx.log.mark();
  await branchButton.scrollIntoViewIfNeeded().catch(() => {});
  await branchButton.hover().catch(() => {});
  await branchButton.click({ timeout: 5000 }).catch(() => branchButton.click({ force: true }));
  let created = null;
  await untilTrue(() => (created = ctx.log.after(branchMark).find((r) => r.msg === 'conversation.branch.created')), 30000, 'conversation.branch.created').catch(() => {});
  await sleep(4000);
  const branchMarkers = await visibleMarkers(ctx);
  await ctx.shot('V3-branch-opened');
  const branchLines = ctx.log.after(branchMark).filter((r) => /branch/i.test(r.msg || '') || READ_LINES.test(r.msg || ''));
  record(ctx, 'V3 branch', { buttons: count, label, created: created || 'NO conversation.branch.created within 30 s',
    source_markers: sourceMarkers, branch_markers: branchMarkers, same: JSON.stringify(sourceMarkers) === JSON.stringify(branchMarkers),
    lines: branchLines.map((r) => pick(r, [...HIST, 'source_conversation_id', 'through_generation', 'copied', 'effect', 'caller', 'site'])) });
  const branchSend = await sendCommitted(ctx, 'witness p2a in branch WITNESS_RECALL');
  await ctx.page.getByText(/recall summary=/).last().waitFor({ timeout: 15000 }).catch(() => {});
  await ctx.shot('V3-branch-first-send');
  record(ctx, 'V3 branch first send', { ...brief(branchSend), different_conversation: branchSend.send?.conversationId !== convA,
    mock_recall: mockRows(ctx).filter((r) => r.kind === 'recall').pop() });

  // SIBLING: another chat's send commits in the same process.
  await sendPrompt(ctx, '/new');
  await sleep(1500);
  const sib = await sendCommitted(ctx, 'witness p2a sibling chat');
  record(ctx, 'SIBLING', { ...brief(sib), different_conversation: sib.send?.conversationId !== convA });
  await ctx.shot('SIBLING-committed');

  // V2 and V4 over the whole run.
  const all = ctx.log.after(start);
  const estimates = all.filter((r) => /next-request estimate/.test(r.msg || ''));
  const byMsg = {};
  for (const r of estimates) byMsg[r.msg] = (byMsg[r.msg] || 0) + 1;
  record(ctx, 'V2 estimates', { counts: byMsg, first: estimates.slice(0, 3), last: estimates.slice(-4) });
  record(ctx, 'V4 fill', { lines: all.filter((r) => /^message: (missing history range filled|history read again in full)$/.test(r.msg || '')),
    below_floor: all.filter((r) => /below.?floor|ErrHistoryBelowFloor|were not read/i.test(JSON.stringify(r))).slice(0, 3) });
  record(ctx, 'host log', { rotation_seen: ctx.log.rotationSeen, history_reads: all.filter((r) => r.msg === 'message: history read').length });
}
