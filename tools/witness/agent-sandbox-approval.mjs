// Real agents tool (sandbox_get / sandbox_set) approval card in a hosted Linux profile, called
// from the hosted Docker scenario after Admin saved agent:prime:main => container alpine:3.21,
// restarted in Full, Chat open idle.
//
// The card is the exact-effect approval (askuser.WaitExact, frontend AskUserDialog's `exact`
// branch): a security title of its own, the complete change text in the card's one exact block,
// and only "Approve this action" / "Deny" answer it. It is host-only: internal/askuser's
// pending(remote) leaves exact questions out and cmd/gormlin/remote_view_session.go stamps the
// LAN viewer "phone". So the harness's page must never carry it (checked here while the card is
// up: non-disclosure, and no fallback where the host answers for the viewer), and the decision is
// made in the app's own window on the Xvfb display: xdotool clicks the card's buttons and an
// scrot picture of that window is kept as the evidence a person reads. It must show "Approve this
// security settings change?", one change line for agent:prime:main from its explicit container
// image to the host OS, and Approve this action / Deny.
//
// Getter proves the row; setting os asks with agent, prior image and host change; Deny changes
// nothing (settings.json + fresh getter); Approve applies and reads back os; restore container
// alpine:3.21 is explicitly approved too. Every tool answer is counted new in the mock log,
// never stale.
import fs from 'node:fs';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { hostWindow } from './host-window.mjs';
import { requireAll, sendPrompt, untilTrue } from './scenarios.mjs';

const AGENT = 'agent:prime:main';
const IMAGE = 'alpine:3.21';
const calls = (...list) => `WITNESS_CALLS ${JSON.stringify(list)}`;

export async function sandboxApproval(ctx) {
  const settingsFile = path.join(ctx.dataRoot, 'settings.json');
  const rowsEqual = (a, b) => JSON.stringify(a) === JSON.stringify(b);
  const mockRows = () => {
    if (!fs.existsSync(ctx.mockLog)) return [];
    return fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean)
      .map((l) => { try { return JSON.parse(l); } catch { return {}; } });
  };
  // One answer per real agents call: tool_search results are the mock's own wiring, not ours.
  const answers = () => mockRows()
    .filter((r) => r.kind === 'tool-result' && !/^call_wit_tool_search/.test(r.for || ''))
    .map((r) => r.content || '');
  const stage = (name, fields, required = {}) => {
    const shown = Object.entries(fields).map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' | ');
    console.log(`sandbox-approval ${name}: ${shown}`);
    if (Array.isArray(ctx.results)) ctx.results.push({ name: `sandbox-approval:${name}`, ...fields });
    requireAll(`sandbox-approval ${name}`, required);
  };
  const storedRows = () => { try { return JSON.parse(fs.readFileSync(settingsFile, 'utf8'))?.config?.Security?.sandboxes; } catch { return undefined; } };
  const storedSummary = () => { const raw = storedRows(); return raw === undefined ? 'config.Security.sandboxes is absent' : raw; };
  // The reply is one JSON object; a note line after it (consumer errors) must not hide it.
  const parseJson = (text) => {
    const start = (text || '').indexOf('{'); const end = (text || '').lastIndexOf('}');
    if (start < 0 || end < start) return null;
    try { return JSON.parse(text.slice(start, end + 1)); } catch { return null; }
  };
  const rowFor = (rows, agent) => (Array.isArray(rows) ? rows.find((r) => r && r.agent === agent) : undefined);
  const otherRows = (rows, agent) => (Array.isArray(rows) ? rows.filter((r) => r && r.agent !== agent) : []);
  const rowIs = (rows, agent, mode, image) => { const row = rowFor(rows, agent); return Boolean(row) && row.mode === mode && (mode === 'container' ? row.image === image : !row.image); };
  const sameSandbox = (read, mode, image) => read?.standing_agent_id === AGENT && read?.explicit?.agent === AGENT
    && read?.explicit?.mode === mode && (mode === 'container' ? read?.explicit?.image === image : !read?.explicit?.image)
    && read?.effective?.mode === mode && (mode !== 'container' || read?.effective?.image === image);

  // Counts every card the harness's page ever shows, so one that came and went is seen too. The
  // count must not move: an exact card is never the LAN viewer's to show.
  await ctx.page.evaluate(() => {
    const seen = new Set();
    window.sandboxApprovalCardsShown = () => seen.size;
    new MutationObserver((list) => {
      for (const node of list.flatMap((m) => [...m.addedNodes])) {
        if (!(node instanceof Element)) continue;
        for (const c of [node, ...node.querySelectorAll('.askUserDialog')]) if (c.matches('.askUserDialog')) seen.add(c);
      }
    }).observe(document.body, { childList: true, subtree: true });
  });
  const cardsShown = () => ctx.page.evaluate(() => window.sandboxApprovalCardsShown());
  const allCards = ctx.page.locator('.askUserDialog');
  // The app's own window, where the card is: pictures, clicks and how far the picture moved.
  const win = await hostWindow(ctx);
  const turnEnded = async (doneBefore) => untilTrue(async () => (await ctx.page.getByText('calls-done', { exact: true }).count()) > doneBefore,
    30000, 'the turn ended').catch(() => {});
  // A getter: one agents sandbox_get call, wait for its new answer and the turn's end.
  const callGetter = async (label) => {
    const before = answers().length;
    const doneBefore = await ctx.page.getByText('calls-done', { exact: true }).count();
    await sendPrompt(ctx, calls({ name: 'agents', args: { action: 'sandbox_get', standing_agent_id: AGENT } }));
    const got = await untilTrue(() => answers().length >= before + 1, 60000, `${label}: the agents tool result reached the model`)
      .then(() => true, () => false);
    await turnEnded(doneBefore);
    return { got, answer: got ? answers().slice(before)[0] : null, read: parseJson(got ? answers().slice(before)[0] : '') };
  };
  const readBack = async (label) => {
    const got = await callGetter(label);
    return { ...got, revision: got.read && Number.isInteger(got.read.revision) ? got.read.revision : null };
  };
  // After an answer: wait for the new tool answer and the turn's end.
  const finishSetter = async (ask, label) => {
    const got = await untilTrue(() => answers().length >= ask.beforeAnswers + 1, 60000,
      `${label}: the agents tool result reached the model`).then(() => true, () => false);
    await turnEnded(ask.doneBefore);
    return { got, answer: got ? answers().slice(ask.beforeAnswers)[0] : '' };
  };
  // What the harness's page must show of a card it may not have: nothing. The change's own words
  // (the exact block's "=>" and "unconfined", the agent's quoted row) must not reach it either.
  const silence = async (before) => {
    const text = await ctx.page.evaluate(() => document.body.innerText).catch(() => '');
    const fields = {
      remote_cards: await allCards.count().catch(() => -1),
      remote_cards_shown: await cardsShown(),
      remote_exact_blocks: await ctx.page.locator('pre.askUserDialog__url').count().catch(() => -1),
      remote_approve_buttons: await ctx.page.getByRole('button', { name: 'Approve this action', exact: true }).count().catch(() => -1),
      remote_deny_buttons: await ctx.page.getByRole('button', { name: 'Deny', exact: true }).count().catch(() => -1),
      remote_names_the_change: /unconfined|=>|sandbox "/.test(text),
    };
    return { fields, required: {
      'the LAN viewer showed no question card at all': fields.remote_cards === 0 && fields.remote_cards_shown === before,
      'the LAN viewer had no exact block and no Approve this action / Deny button': fields.remote_exact_blocks === 0
        && fields.remote_approve_buttons === 0 && fields.remote_deny_buttons === 0,
      'the LAN viewer never named the change (nothing fell back to it)': !fields.remote_names_the_change,
    } };
  };
  // One setter request. The card comes up in the app's own window and nothing answers the tool
  // until a click lands on it; the picture of the card is kept as evidence under a clear name.
  const askOnHost = async (label, args) => {
    const beforeAnswers = answers().length;
    const doneBefore = await ctx.page.getByText('calls-done', { exact: true }).count();
    const cardsBefore = await cardsShown();
    const mark = ctx.log.mark();
    win.find();
    const picture = path.join(ctx.outDir, `host-window-${label}.png`);
    await win.keep(win.capture(picture));
    await sendPrompt(ctx, calls({ name: 'agents', args }));
    const shown = await win.waitCard(picture);
    const evidence = path.join(ctx.outDir, `approval-${label}-host-card.png`);
    if (shown) fs.copyFileSync(picture, evidence);
    const { fields, required } = await silence(cardsBefore);
    const answered = answers().length - beforeAnswers;
    return { label, picture, evidence, shown, beforeAnswers, doneBefore, cardsBefore, mark, fields, required, answered };
  };
  // The click that answers a card. A null offset clicks the filled button itself (the card's
  // primary answer); a number clicks that many px right of the button's right edge, where the
  // neutral button one --space-md (12 px) gap further right is "Deny" (about 70 px wide, so 48 is
  // well inside it). Overshooting reaches Dismiss, which declines as well; a click in the gap
  // changes nothing, so the offsets are tried until the tool answers.
  const decide = async (ask, offsets) => {
    const [box] = await win.primary(ask.picture);
    if (!box) throw new Error(`${ask.label}: no filled button on the card in the app's window (${ask.evidence})`);
    const answered = (ms) => untilTrue(() => answers().length > ask.beforeAnswers, ms, `${ask.label}: the tool result`)
      .then(() => true, () => false);
    for (const dx of offsets) {
      const x = Math.round(dx === null ? box.left + box.width / 2 : box.right + dx);
      const y = Math.round((box.top + box.bottom) / 2);
      console.log(`sandbox-approval ${ask.label}: clicking (${x}, ${y}) in window ${win.win.id}`);
      win.click(x, y);
      if (await answered(8000)) return { box, x, y, dx };
      // Still no answer: either the card is up and the click missed it, or the click answered and
      // the answer is still on its way (the window is back to the page by then).
      if ((await win.moved(win.capture(ask.picture))) < 0.75) {
        if (await answered(30000)) return { box, x, y, dx };
        throw new Error(`${ask.label}: the card left the window without answering the tool (clicked ${x},${y}; ${ask.evidence})`);
      }
    }
    throw new Error(`${ask.label}: no click on the card answered it (tried +${offsets.join(', +')} px right of the filled button; ${ask.evidence})`);
  };

  // Preconditions: the Admin-saved row is on disk, Chat is open at Full tier and idle.
  const initialRows = storedRows();
  const tierFull = await ctx.page.getByRole('button', { name: /^Permission tier: Full/ }).isVisible().catch(() => false);
  const composerVisible = await ctx.page.getByLabel('Message', { exact: true }).isVisible().catch(() => false);
  const openCards = await allCards.count().catch(() => 0);
  const window = win.find();
  // A card already up would show its filled button, and its scrim would be in the picture the
  // first card is compared against.
  const before = path.join(ctx.outDir, 'host-window-precondition.png');
  await win.keep(win.capture(before));
  const hostCards = await win.primary(before);
  stage('precondition', {
    stored_sandboxes: storedSummary(),
    permission_tier_full: tierFull,
    chat_composer_visible: composerVisible,
    open_ask_cards: openCards,
    host_cards_open: hostCards.length,
    host_window: `id=${window.id} ${window.width}x${window.height} at ${window.x},${window.y}`,
    host_window_before: before,
    capture_tool: win.tool,
  }, {
    'Admin saved agent:prime:main container alpine:3.21 in settings.json': rowIs(initialRows, AGENT, 'container', IMAGE),
    'Chat is at Full permission tier': tierFull,
    'Chat is open': composerVisible,
    'no question card is already open': openCards === 0,
    'no card is already up in the app\'s own window': hostCards.length === 0,
    'the app has a window on the display to answer the card in': window.id > 0 && window.width > 400 && window.height > 300,
    'the display can be pictured with scrot or ImageMagick import': win.tool !== null,
  });
  await ctx.shot('approval-precondition');
  // 1. The getter must report the saved container and image.
  const first = await readBack('sandbox_get initial');
  const initialRevision = first.revision;
  stage('get-initial', {
    tool_result: first.answer,
    explicit: first.read?.explicit,
    effective: first.read?.effective,
    revision: first.revision,
  }, {
    'the getter tool result reached the model': first.got,
    'sandbox_get names the agent and its explicit container row': first.read?.explicit?.agent === AGENT
      && first.read?.explicit?.mode === 'container' && first.read?.explicit?.image === IMAGE,
    'the effective sandbox is container alpine:3.21': sameSandbox(first.read, 'container', IMAGE),
    'the getter reported a configuration revision': initialRevision !== null,
  });
  await ctx.shot('approval-get-initial');
  // 2. Ask for os: the card must come up in the app's own window, name the agent, the prior image
  // and the host change. Deny it there.
  const osRequest = { action: 'sandbox_set', standing_agent_id: AGENT, sandbox_mode: 'os' };
  const denyAsk = await askOnHost('os-deny', osRequest);
  stage('os-card-deny', {
    host_card: denyAsk.evidence,
    ...denyAsk.fields,
    tool_answered_before_the_click: denyAsk.answered,
  }, {
    'the exact card came up in the app\'s own window': denyAsk.shown,
    ...denyAsk.required,
    'the agents tool was still waiting for the operator while the card was up': denyAsk.answered === 0,
  });
  await ctx.shot('approval-os-deny-card');
  const denyClick = denyAsk.shown ? await decide(denyAsk, [48, 36, 60]) : null;
  const denyDone = await finishSetter(denyAsk, 'os deny');
  await sleep(500);
  const denyGone = await win.moved(win.capture(denyAsk.picture));
  fs.copyFileSync(denyAsk.picture, path.join(ctx.outDir, 'approval-os-deny-host-after.png'));
  const afterDenyRows = storedRows();
  const denyLogs = ctx.log.after(denyAsk.mark);
  const declined = denyLogs.find((r) => r.msg === 'security edit declined') || null;
  const appliedDuringDeny = denyLogs.find((r) => r.msg === 'security settings committed' || r.msg === 'agent.sandbox_set applied') || null;
  stage('os-denied', {
    clicked: denyClick ? `${denyClick.x},${denyClick.y} (+${denyClick.dx} px right of the filled ${denyClick.box.width}x${denyClick.box.height} button at ${denyClick.box.left},${denyClick.box.top})` : 'no click',
    tool_result: denyDone.answer,
    decline_receipt: declined ? `source=${declined.source} cause=${declined.cause}` : 'no security edit declined receipt',
    stored_sandboxes: storedSummary(),
  }, {
    'the declined tool result reached the model': denyDone.got,
    'the tool result says the sandbox was not changed because the operator did not allow it': /not changed/i.test(denyDone.answer)
      && /did not allow|not approved|declined/i.test(denyDone.answer),
    'the host logged the security edit declined from agents-tool': declined?.source === 'agents-tool',
    'the operator answered the card (selected) rather than dismissing it': /did not allow it \(selected\)/.test(declined?.cause || ''),
    'nothing was applied': !appliedDuringDeny,
    'the card left the app\'s window after the click': denyGone >= 0 && denyGone < 0.75,
    'settings.json config.Security.sandboxes is unchanged': rowsEqual(afterDenyRows, initialRows) && rowIs(afterDenyRows, AGENT, 'container', IMAGE),
  });
  await ctx.shot('approval-os-denied');
  // Independent getter after Deny: still the saved container row, same revision.
  const second = await readBack('sandbox_get after deny');
  stage('get-after-deny', {
    tool_result: second.answer,
    explicit: second.read?.explicit,
    effective: second.read?.effective,
    revision: second.revision,
    revision_same_as_initial: second.revision === initialRevision,
  }, {
    'the independent getter result reached the model': second.got,
    'sandbox_get still reports container alpine:3.21': sameSandbox(second.read, 'container', IMAGE),
    'the configuration revision did not move backwards': Number.isInteger(second.revision) && second.revision >= initialRevision,
  });
  // 3. The same request, allowed in the app's window: os is applied, read back and stored.
  const allowAsk = await askOnHost('os-allow', osRequest);
  const allowClick = allowAsk.shown ? await decide(allowAsk, [null]) : null;
  stage('os-card-allow', {
    host_card: allowAsk.evidence,
    ...allowAsk.fields,
    tool_answered_before_the_click: allowAsk.answered,
  }, {
    'the same request raised a new card in the app\'s own window': allowAsk.shown && allowAsk.answered === 0,
    ...allowAsk.required,
    'the card has the shape of the one denied: the same filled button in the same place': Boolean(allowClick && denyClick)
      && Math.abs(allowClick.box.left - denyClick.box.left) <= 2 && Math.abs(allowClick.box.top - denyClick.box.top) <= 2
      && allowClick.box.width === denyClick.box.width && allowClick.box.height === denyClick.box.height,
  });
  await ctx.shot('approval-os-allow-card');
  const allowDone = await finishSetter(allowAsk, 'os allow');
  const osRead = parseJson(allowDone.answer || '');
  const osLogs = ctx.log.after(allowAsk.mark);
  const osApproved = osLogs.find((r) => r.msg === 'security edit approved') || null;
  const osCommitted = osLogs.find((r) => r.msg === 'security settings committed') || null;
  const osApplied = osLogs.find((r) => r.msg === 'agent.sandbox_set applied') || null;
  const afterOsRows = storedRows();
  stage('os-applied', {
    clicked: allowClick ? `${allowClick.x},${allowClick.y} on the filled button` : 'no click',
    tool_result: allowDone.answer,
    approval_receipt: osApproved ? `source=${osApproved.source} command_id=${osApproved.command_id}` : 'no security edit approved receipt',
    commit_receipt: osCommitted ? `source=${osCommitted.source} resulting_revision=${osCommitted.resulting_revision} sandboxes=${osCommitted.sandboxes}` : 'no security settings committed receipt',
    set_receipt: osApplied ? `outcome=${osApplied.outcome} effective_mode=${osApplied.effective_mode} revision=${osApplied.revision}` : 'no agent.sandbox_set applied receipt',
    stored_sandboxes: storedSummary(),
  }, {
    'the allowed tool result reached the model': allowDone.got,
    'the setter reply reports the explicit and effective os sandbox for the agent': sameSandbox(osRead, 'os'),
    'the reply has no consumer errors': !osRead?.consumer_errors?.length,
    'the reply revision moved forward': Number.isInteger(osRead?.revision) && osRead.revision > initialRevision,
    'the host logged the approved agents-tool Security edit and the applied set': osApproved?.source === 'agents-tool'
      && osApplied?.outcome === 'applied' && osApplied?.effective_mode === 'os',
    'settings.json holds the os row and leaves other rows alone': rowIs(afterOsRows, AGENT, 'os')
      && rowsEqual(otherRows(afterOsRows, AGENT), otherRows(initialRows, AGENT)),
  });
  await ctx.shot('approval-os-applied');
  // Fresh readback of the applied OS sandbox.
  const third = await readBack('sandbox_get after os');
  stage('get-after-os', {
    tool_result: third.answer,
    explicit: third.read?.explicit,
    effective: third.read?.effective,
    revision: third.revision,
  }, {
    'the fresh readback reached the model': third.got,
    'sandbox_get reports explicit and effective os after Allow': sameSandbox(third.read, 'os'),
    'the fresh readback is at or past the applied revision': Number.isInteger(third.revision) && third.revision >= osRead?.revision,
  });
  // 4. Restore container alpine:3.21 under its own explicit Allow in the app's window.
  const restoreAsk = await askOnHost('restore', { action: 'sandbox_set', standing_agent_id: AGENT, sandbox_mode: 'container', sandbox_image: IMAGE });
  const restoreClick = restoreAsk.shown ? await decide(restoreAsk, [null]) : null;
  stage('restore-card', {
    host_card: restoreAsk.evidence,
    ...restoreAsk.fields,
    clicked: restoreClick ? `${restoreClick.x},${restoreClick.y} on the filled button` : 'no click',
  }, {
    'the restore request raised a new card in the app\'s own window': restoreAsk.shown && restoreAsk.answered === 0,
    ...restoreAsk.required,
  });
  await ctx.shot('approval-restore-card');
  const restoreDone = await finishSetter(restoreAsk, 'restore allow');
  const restoreRead = parseJson(restoreDone.answer || '');
  const restoreLogs = ctx.log.after(restoreAsk.mark);
  const restoreApproved = restoreLogs.find((r) => r.msg === 'security edit approved') || null;
  const restoreCommitted = restoreLogs.find((r) => r.msg === 'security settings committed') || null;
  const restoreApplied = restoreLogs.find((r) => r.msg === 'agent.sandbox_set applied') || null;
  const afterRestoreRows = storedRows();
  stage('restore-applied', {
    tool_result: restoreDone.answer,
    approval_receipt: restoreApproved ? `source=${restoreApproved.source} command_id=${restoreApproved.command_id}` : 'no security edit approved receipt',
    commit_receipt: restoreCommitted ? `source=${restoreCommitted.source} resulting_revision=${restoreCommitted.resulting_revision} sandboxes=${restoreCommitted.sandboxes}` : 'no security settings committed receipt',
    set_receipt: restoreApplied ? `outcome=${restoreApplied.outcome} effective_mode=${restoreApplied.effective_mode} revision=${restoreApplied.revision}` : 'no agent.sandbox_set applied receipt',
    stored_sandboxes: storedSummary(),
  }, {
    'the restore tool result reached the model': restoreDone.got,
    'the setter reply reports the explicit and effective container alpine:3.21 for the agent': sameSandbox(restoreRead, 'container', IMAGE),
    'the reply has no consumer errors': !restoreRead?.consumer_errors?.length,
    'the reply revision moved forward': Number.isInteger(restoreRead?.revision) && restoreRead.revision > osRead?.revision,
    'the host logged the approved agents-tool Security edit and the applied set': restoreApproved?.source === 'agents-tool'
      && restoreApplied?.outcome === 'applied' && restoreApplied?.effective_mode === 'container',
    'settings.json restored the container row and leaves other rows alone': rowIs(afterRestoreRows, AGENT, 'container', IMAGE)
      && rowsEqual(otherRows(afterRestoreRows, AGENT), otherRows(initialRows, AGENT)),
  });
  await ctx.shot('approval-restore-applied');
  // Fresh readback and stored row after the restore.
  const fourth = await readBack('sandbox_get final');
  stage('get-final', {
    tool_result: fourth.answer,
    explicit: fourth.read?.explicit,
    effective: fourth.read?.effective,
    revision: fourth.revision,
    stored_sandboxes: storedSummary(),
  }, {
    'the fresh readback after restore reached the model': fourth.got,
    'sandbox_get reports container alpine:3.21 again': sameSandbox(fourth.read, 'container', IMAGE),
    'the fresh readback is at or past the restored revision': Number.isInteger(fourth.revision) && fourth.revision >= restoreRead?.revision,
    'settings.json still holds the restored container row': rowIs(storedRows(), AGENT, 'container', IMAGE),
  });
  await ctx.shot('approval-get-final');
}
