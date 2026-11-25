// archive-months: archived chats and jobs are kept by month (ruling gormlin:198). Steps:
//  1. make two chats and two finished subagents (mock WITNESS_CHILD), archive the chats from the picker and the
//     children from the Board: each lands in transcripts/archive/<this month>/ or jobs/archive/child/<this month>/;
//  2. stop; put one chat and one child back flat, as an earlier version archived them, dated last month (the child's
//     updated_at, the chat's saved summary); start: the boot movers file them into <last month>/ and log their
//     receipts; Board > Archived jobs and the picker's Archived list group by month;
//  3. press Delete this month for last month in both lists: each item goes through its own delete, the result is
//     said in plain words, and the month's files are gone;
//  4. stop; delete this month's folders by hand (rm -r); start: both lists are empty and the boot logs no WARN or
//     ERROR about the archive.
import fs from 'node:fs';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { sendPrompt, untilLine, untilTrue, report } from './scenarios.mjs';

const pad = (n) => String(n).padStart(2, '0');
const monthOf = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}`; // local time, as the host names its folders
const lastMonthDay = () => { const d = new Date(); d.setDate(1); d.setMonth(d.getMonth() - 1); d.setDate(15); d.setHours(12, 0, 0, 0); return d; };
const ls = (dir) => (fs.existsSync(dir) ? fs.readdirSync(dir) : []);
const archiveWords = /archiv|month|stamp|summar|transcript|leftover/i;

async function newChat(ctx, text) {
  const composer = ctx.page.getByLabel('Message', { exact: true });
  await composer.fill('/new');
  await ctx.page.getByRole('button', { name: 'Send message' }).click();
  await sleep(3000);
  const replies = await ctx.page.getByText('mock reply').count();
  await sendPrompt(ctx, text);
  await untilTrue(async () => (await ctx.page.getByText('mock reply').count()) > replies, 30000, eply to '${text}').catch(() => {});
  await sleep(1500);
}

// Archive the first conversation of the picker that is not the current one.
async function archiveOneChat(ctx) {
  const { page } = ctx;
  await page.getByRole('button', { name: /^All conversations/ }).first().click();
  await sleep(1000);
  const items = page.locator('.conversationWorkflowControls__item');
  for (let i = 0; i < await items.count(); i++) {
    const row = items.nth(i).locator('.conversationWorkflowControls__row');
    if (await row.getAttribute('aria-current')) continue;
    await items.nth(i).locator('.conversationWorkflowControls__more').click();
    await sleep(500);
    await items.nth(i).getByRole('button', { name: /^Archive / }).click();
    await sleep(2500);
    break;
  }
  await page.keyboard.press('Escape').catch(() => {});
  await sleep(500);
}

async function openBoardArchived(ctx) {
  const { page } = ctx;
  await page.getByRole('button', { name: 'Board' }).first().click();
  await sleep(1500);
  const show = page.getByRole('button', { name: 'Show archived jobs' });
  if (await show.isVisible().catch(() => false)) await show.click();
  else await page.getByRole('button', { name: 'Refresh archived jobs' }).click().catch(() => {});
  await sleep(3000);
  return page.locator('section[aria-labelledby="board-archived-heading"]');
}

async function openChatArchived(ctx) {
  const { page } = ctx;
  await page.getByRole('tab', { name: 'Chat' }).first().click().catch(() => {});
  await sleep(800);
  let toggle = page.getByRole('button', { name: /^Archived.$|^Hide archived$/ });
  if (!(await toggle.first().isVisible().catch(() => false))) {
    await page.getByRole('button', { name: /^All conversations/ }).first().click();
    await sleep(800);
    toggle = page.getByRole('button', { name: /^Archived.$|^Hide archived$/ });
  }
  if ((await toggle.first().innerText()).startsWith('Hide')) { await toggle.first().click(); await sleep(300); }
  await toggle.first().click();
  await sleep(3000);
  return page.locator('.archivedConversations');
}

const text = async (locator) => (await locator.innerText().catch(() => '')).replace(/\s+/g, ' ').trim();

async function deleteMonth(ctx, where, label) {
  const { page } = ctx;
  await where.getByRole('button', { name: `Delete this month, ${label}` }).click();
  await where.getByRole('button', { name: `Confirm delete ${label}` }).click();
  const status = where.getByText(new RegExp(`(Deleted \\d+ of \\d+|Nothing is left in) .*${label}`));
  await status.first().waitFor({ state: 'visible', timeout: 60000 }).catch(() => {});
  void page;
  return text(status.first());
}

export async function archiveMonths(ctx) {
  const { page } = ctx;
  const root = ctx.dataRoot;
  const thisMonth = monthOf(new Date());
  const last = lastMonthDay();
  const lastMonth = monthOf(last);
  const lastLabel = last.toLocaleString('en-US', { month: 'long', year: 'numeric' });
  const t0 = ctx.log.mark();

  // 1. Two chats and two finished subagents, archived through the UI.
  for (const step of ['a', 'b']) await newChat(ctx, `witness archive months chat ${step}`);
  for (const step of ['one', 'two']) {
    await sendPrompt(ctx, `witness archive months ${step} WITNESS_CHILD`);
    await page.locator('[aria-label^="Child result from"]').nth(step === 'one' ? 0 : 1).waitFor({ state: 'visible', timeout: 60000 }).catch(() => {});
    await sleep(2000);
  }
  await page.getByRole('button', { name: 'Board' }).first().click();
  for (let k = 0; k < 2; k++) {
    const archive = page.getByRole('button', { name: /^Archive .*witness child labels/ }).first();
    await archive.waitFor({ state: 'visible', timeout: 30000 });
    await archive.click();
    await sleep(2500);
  }
  await newChat(ctx, 'witness archive months current chat');
  for (let k = 0; k < 2; k++) await archiveOneChat(ctx);
  const chatMonth = path.join(root, 'transcripts', 'archive', thisMonth);
  const childMonth = path.join(root, 'jobs', 'archive', 'child', thisMonth);
  await untilTrue(() => ls(chatMonth).filter((f) => f.endsWith('.jsonl.gz')).length >= 2 && ls(childMonth).filter((f) => f.endsWith('.json')).length >= 2, 30000, 'two chats and two children in this month\'s folders');
  const afterArchive = { chats: ls(chatMonth).filter((f) => f.endsWith('.gz')), children: ls(childMonth).filter((f) => f.endsWith('.json')) };
  await ctx.shot('archive-months-archived');

  // 2. One of each back flat, dated last month; restart.
  let flatChat = '', flatChild = '';
  const tBoot1 = ctx.log.mark();
  await ctx.restartApp(() => {
    const chatFlat = path.join(root, 'transcripts', 'archive');
    flatChat = afterArchive.chats[0];
    fs.renameSync(path.join(chatMonth, flatChat), path.join(chatFlat, flatChat));
    fs.utimesSync(path.join(chatFlat, flatChat), last, last); // the mover's fallback when no summary was saved yet
    const summaryName = flatChat.replace(/\.jsonl\.gz$/, '.json');
    const summary = path.join(chatMonth, 'summaries', summaryName);
    if (fs.existsSync(summary)) {
      const sum = JSON.parse(fs.readFileSync(summary, 'utf8'));
      if (sum.facts) sum.facts.UpdatedAt = last.toISOString();
      fs.mkdirSync(path.join(chatFlat, 'summaries'), { recursive: true });
      fs.writeFileSync(path.join(chatFlat, 'summaries', summaryName), JSON.stringify(sum));
      fs.rmSync(summary);
    }
    flatChild = afterArchive.children[0].replace(/\.json$/, '');
    const childFlat = path.join(root, 'jobs', 'archive', 'child');
    for (const f of ls(childMonth).filter((f) => f.startsWith(`${flatChild}.`))) fs.renameSync(path.join(childMonth, f), path.join(childFlat, f));
    const envelope = path.join(childFlat, `${flatChild}.json`);
    const job = JSON.parse(fs.readFileSync(envelope, 'utf8'));
    job.updated_at = last.toISOString();
    job.created_at = new Date(last.getTime() - 3600e3).toISOString();
    fs.writeFileSync(envelope, JSON.stringify(job));
  });
  const jobsMoved = await untilLine(ctx, tBoot1, (r) => r.msg === 'jobs archive filed by month', 60000);
  const chatsMoved = await untilLine(ctx, tBoot1, (r) => r.msg === 'conversation archive filed by month', 60000);
  const filed = {
    chat: fs.existsSync(path.join(root, 'transcripts', 'archive', lastMonth, flatChat)),
    child: fs.existsSync(path.join(root, 'jobs', 'archive', 'child', lastMonth, `${flatChild}.json`)),
  };
  const board = await openBoardArchived(ctx);
  await ctx.shot('archive-months-board-grouped');
  const boardGrouped = await text(board);
  const boardDelete = await deleteMonth(ctx, board, lastLabel);
  await sleep(1500);
  await ctx.shot('archive-months-board-after-delete');
  const chats = await openChatArchived(ctx);
  await ctx.shot('archive-months-chats-grouped');
  const chatsGrouped = await text(chats);
  const chatsDelete = await deleteMonth(ctx, chats, lastLabel);
  await sleep(1500);
  await ctx.shot('archive-months-chats-after-delete');
  const lastMonthLeft = { chat: ls(path.join(root, 'transcripts', 'archive', lastMonth)).filter((f) => f.startsWith('gen-')), child: ls(path.join(root, 'jobs', 'archive', 'child', lastMonth)).filter((f) => f.endsWith('.json')) };

  // 4. This month's folders deleted by hand while the app is stopped.
  const tBoot2 = ctx.log.mark();
  await ctx.restartApp(() => {
    fs.rmSync(chatMonth, { recursive: true, force: true });
    fs.rmSync(childMonth, { recursive: true, force: true });
  });
  await sleep(8000); // the after-publish work (movers, child labels, the work command index) runs meanwhile
  const boardEnd = await text(await openBoardArchived(ctx));
  await ctx.shot('archive-months-board-after-hand-delete');
  const chatsEnd = await text(await openChatArchived(ctx));
  await ctx.shot('archive-months-chats-after-hand-delete');
  const warns = ctx.log.after(tBoot2).filter((r) => r.level === 'WARN' || r.level === 'ERROR');
  const archiveWarns = warns.filter((r) => archiveWords.test(JSON.stringify(r)));

  report(ctx, 'archive-months', t0, {
    this_month: thisMonth, last_month: lastMonth,
    archived_into_this_month: `chats=${afterArchive.chats.length} children=${afterArchive.children.length}`,
    jobs_receipt: jobsMoved ? `listed=${jobsMoved.listed} moved=${jobsMoved.moved} months=${JSON.stringify(jobsMoved.months)} failed=${jobsMoved.failed} skipped_kinds=${JSON.stringify(jobsMoved.skipped_kinds)} elapsed_ms=${jobsMoved.elapsed_ms}` : 'NO jobs archive filed by month line within 60 s',
    chats_receipt: chatsMoved ? `listed=${chatsMoved.listed} moved=${chatsMoved.moved} months=${JSON.stringify(chatsMoved.months)} failed=${chatsMoved.failed} elapsed_ms=${chatsMoved.elapsed_ms}` : 'NO conversation archive filed by month line within 60 s',
    filed_into_last_month: `chat=${filed.chat} child=${filed.child}`,
    board_grouped: boardGrouped.slice(0, 600),
    board_delete_month: boardDelete || 'no result line',
    chats_grouped: chatsGrouped.slice(0, 600),
    chats_delete_month: chatsDelete || 'no result line',
    last_month_files_left: `chat=${lastMonthLeft.chat.length} child=${lastMonthLeft.child.length}`,
    board_after_hand_delete: boardEnd.slice(0, 300),
    chats_after_hand_delete: chatsEnd.slice(0, 300),
    warn_error_after_hand_delete_boot: warns.map((r) => `${r.level}:${r.msg}`).join(' | ') || 'none',
    archive_warns_after_hand_delete_boot: archiveWarns.map((r) => `${r.level}:${r.msg}`).join(' | ') || 'none',
  });
  const ok = jobsMoved?.moved >= 1 && chatsMoved?.moved >= 1 && filed.chat && filed.child && /Deleted 1 of 1/.test(boardDelete) && /Deleted 1 of 1/.test(chatsDelete)
    && lastMonthLeft.chat.length === 0 && lastMonthLeft.child.length === 0 && /Nothing is archived/.test(boardEnd) && /No archived conversations/.test(chatsEnd) && archiveWarns.length === 0;
  if (!ok) throw new Error('archive-months: a step did not do what it should; see the lines above');
}
