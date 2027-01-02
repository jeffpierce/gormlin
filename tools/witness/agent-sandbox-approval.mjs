// Real agents tool (sandbox_get / sandbox_set) approval card in a hosted Linux
// profile, called from the hosted Docker scenario after Admin saved
// agent:prime:main => container alpine:3.21, restarted in Full, Chat open idle.
// The card is the exact-effect approval (askuser.WaitExact, frontend
// AskUserDialog's `exact` branch): a security title of its own, the complete
// change text in the card's one exact block (pre.askUserDialog__url), and only
// "Approve this action" / "Deny" — no option list, no typed answer.
// Getter proves the row; setting os asks with agent, prior image and host
// change; Deny changes nothing (settings.json + fresh getter); Approve applies
// and reads back os; restore container alpine:3.21 is explicitly approved too.
// Every tool answer is counted new in the mock log, never stale.
import fs from 'node:fs';
import path from 'node:path';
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
  // The card's one changed row reads `sandbox "<id>": <before> => <after>`; the words around it may change,
  // so only the two sides of the arrow are compared, by meaning (mode, image, host effect).
  const sides = (text) => {
    const m = /sandbox\s+["'\u201c]?agent:prime:main["'\u201d]?\s*:\s*([\s\S]*?)=>\s*([\s\S]*)$/i.exec(text || '');
    return m ? { from: m[1], to: m[2] } : null;
  };
  const oneChange = (text) => (String(text).match(/=>/g) || []).length === 1;
  const isContainer = (side) => Boolean(side) && /container/i.test(side) && side.includes(IMAGE);
  const isHostOs = (side) => Boolean(side) && /\bos\b/i.test(side) && /host/i.test(side) && /unconfined/i.test(side) && !side.includes(IMAGE);
  const rowIs = (rows, agent, mode, image) => { const row = rowFor(rows, agent); return Boolean(row) && row.mode === mode && (mode === 'container' ? row.image === image : !row.image); };

  // Counts every card the page ever shows, so one that came and went is seen too.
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
  const card = allCards.last(); // the newest dialog; a strict locator would fail on two
  // The exact-effect card: heading in .gormlin-modal-title, complete change in its one
  // exact block, answers only through the Approve/Deny buttons it renders.
  const exactBlock = () => card.locator('pre.askUserDialog__url').first();
  const cardTitle = () => card.locator('.gormlin-modal-title').first().innerText().catch(() => '');
  const cardExact = async () => (((await exactBlock().count().catch(() => 0)) > 0)
    ? (await exactBlock().innerText().catch(() => '')).trim() : '');
  const buttonCount = (name) => card.getByRole('button', { name, exact: true }).count().catch(() => -1);
  const choiceCount = () => card.locator('fieldset.askUserDialog__choices').count().catch(() => -1);
  const inputCount = () => card.locator('input[type="radio"], input[type="checkbox"]').count().catch(() => -1);
  const readCard = async () => ({ title: await cardTitle(), exactText: await cardExact(),
    text: await card.innerText().catch(() => '') });
  const answerCard = async (label) => {
    await card.getByRole('button', { name: label, exact: true }).click();
  };

  // A getter: one agents sandbox_get call, wait for its new answer and the turn's end.
  const callGetter = async (label) => {
    const before = answers().length;
    const doneBefore = await ctx.page.getByText('calls-done', { exact: true }).count();
    await sendPrompt(ctx, calls({ name: 'agents', args: { action: 'sandbox_get', standing_agent_id: AGENT } }));
    const got = await untilTrue(() => answers().length >= before + 1, 60000, `${label}: the agents tool result reached the model`)
      .then(() => true, () => false);
    await untilTrue(async () => (await ctx.page.getByText('calls-done', { exact: true }).count()) > doneBefore,
      30000, `${label}: the turn ended`).catch(() => {});
    return { got, answer: got ? answers().slice(before)[0] : null };
  };
  // A setter request: send it and wait for its own new Ask card (or show it did not come).
  const sendSetter = async (label, args) => {
    const beforeAnswers = answers().length;
    const doneBefore = await ctx.page.getByText('calls-done', { exact: true }).count();
    const cardsBefore = await cardsShown();
    const mark = ctx.log.mark();
    await sendPrompt(ctx, calls({ name: 'agents', args }));
    let cardSeen = true;
    await untilTrue(async () => (await cardsShown()) > cardsBefore && await card.isVisible(),
      60000, `${label}: the Ask card appeared`).catch(() => { cardSeen = false; });
    // The exact block is filled by the same render; wait for its text so a card read is never half a card.
    if (cardSeen) await untilTrue(async () => (await cardExact()) !== '', 15000,
      `${label}: the complete change text appeared`).catch(() => {});
    const shown = cardSeen ? await readCard() : { title: '', exactText: '', text: '' };
    return { beforeAnswers, doneBefore, cardsBefore, mark, cardSeen, ...shown };
  };
  // After the operator answers: wait for the new tool answer and the turn's end.
  const finishSetter = async (pending, label) => {
    const got = await untilTrue(() => answers().length >= pending.beforeAnswers + 1, 60000,
      `${label}: the agents tool result reached the model`).then(() => true, () => false);
    await untilTrue(async () => (await ctx.page.getByText('calls-done', { exact: true }).count()) > pending.doneBefore,
      30000, `${label}: the turn ended`).catch(() => {});
    return { got, answer: got ? answers().slice(pending.beforeAnswers)[0] : '' };
  };
  // Preconditions: the Admin-saved row is on disk, Chat is open at Full tier and idle.
  const initialRows = storedRows();
  const tierFull = await ctx.page.getByRole('button', { name: /^Permission tier: Full/ }).isVisible().catch(() => false);
  const composerVisible = await ctx.page.getByLabel('Message', { exact: true }).isVisible().catch(() => false);
  const openCards = await allCards.count().catch(() => 0);
  stage('precondition', {
    stored_sandboxes: storedSummary(),
    permission_tier_full: tierFull,
    chat_composer_visible: composerVisible,
    open_ask_cards: openCards,
  }, {
    'Admin saved agent:prime:main container alpine:3.21 in settings.json': rowIs(initialRows, AGENT, 'container', IMAGE),
    'Chat is at Full permission tier': tierFull,
    'Chat is open': composerVisible,
    'no question card is already open': openCards === 0,
  });
  await ctx.shot('approval-precondition');
  // 1. The getter must report the saved container and image.
  const first = await callGetter('sandbox_get initial');
  const initialRead = parseJson(first.answer || '');
  const initialRevision = initialRead && Number.isInteger(initialRead.revision) ? initialRead.revision : null;
  stage('get-initial', {
    tool_result: first.answer,
    explicit: initialRead?.explicit,
    effective: initialRead?.effective,
    revision: initialRead?.revision,
  }, {
    'the getter tool result reached the model': first.got,
    'sandbox_get names the agent and its explicit container row': initialRead?.standing_agent_id === AGENT
      && initialRead?.explicit?.agent === AGENT && initialRead?.explicit?.mode === 'container' && initialRead?.explicit?.image === IMAGE,
    'the effective sandbox is container alpine:3.21': initialRead?.effective?.mode === 'container' && initialRead?.effective?.image === IMAGE,
    'the getter reported a configuration revision': initialRevision !== null,
  });
  await ctx.shot('approval-get-initial');
  // 2. Ask for os: the card must name the agent, the prior image and the host change; Deny it.
  const osRequest = { action: 'sandbox_set', standing_agent_id: AGENT, sandbox_mode: 'os' };
  const denyAsk = await sendSetter('os deny card', osRequest);
  const denyApprovals = await buttonCount('Approve this action');
  const denyDenies = await buttonCount('Deny');
  const denyChoices = await choiceCount();
  const denyInputs = await inputCount();
  const denyTyped = await buttonCount('Type your own');
  stage('os-card-deny', {
    card_shown: denyAsk.cardSeen,
    card_title: denyAsk.title,
    card_details: denyAsk.exactText,
    card_text: denyAsk.text,
    approve_button: denyApprovals,
    deny_button: denyDenies,
    choice_sets: denyChoices,
    choice_inputs: denyInputs,
    typed_button: denyTyped,
  }, {
    'the Ask card appeared for sandbox_set os': denyAsk.cardSeen,
    'the card carries a security title of its own, not the change rows': denyAsk.title.trim().length > 0
      && /security/i.test(denyAsk.title) && !denyAsk.title.includes('=>'),
    'the card names the agent': denyAsk.text.includes(AGENT),
    'the complete change sits in the card exact block, not in the title': denyAsk.exactText.length > 0
      && denyAsk.exactText.includes(AGENT) && oneChange(denyAsk.exactText),
    'the exact block shows the prior container image alpine:3.21 as the before side': isContainer(sides(denyAsk.exactText)?.from),
    'the exact block states the proposed change as the host OS sandbox, unconfined at Full access': isHostOs(sides(denyAsk.exactText)?.to),
    'the card names the agents-tool source and the security settings': denyAsk.text.includes('agents-tool') && /security/i.test(denyAsk.text),
    'the card lists exactly one changed row': oneChange(denyAsk.text),
    'the card offers Approve this action and Deny': denyApprovals > 0 && denyDenies > 0,
    'nothing else answers it: no option list, no choice input, no typed answer': denyChoices === 0 && denyInputs === 0 && denyTyped === 0,
    'the exact block lists no unrelated rule or egress change': !/(?:^|\n)[+~-] rule /.test(denyAsk.exactText) && !denyAsk.exactText.includes('egress:'),
  });
  await ctx.shot('approval-os-deny-card');
  await answerCard('Deny');
  const denyDone = await finishSetter(denyAsk, 'os deny');
  const afterDenyRows = storedRows();
  const denyLogs = ctx.log.after(denyAsk.mark);
  const declined = denyLogs.find((r) => r.msg === 'security edit declined') || null;
  const setFailed = denyLogs.find((r) => /^agent\.sandbox_set /.test(r.msg || '') && r.msg !== 'agent.sandbox_set applied') || null;
  const appliedDuringDeny = denyLogs.find((r) => r.msg === 'security settings committed' || r.msg === 'agent.sandbox_set applied'
    || (r.msg === 'configuration action committed' && r.outcome === 'applied')) || null;
  stage('os-denied', {
    tool_result: denyDone.answer,
    decline_receipt: declined ? `source=${declined.source} cause=${declined.cause}` : 'no security edit declined receipt',
    set_failed_receipt: setFailed ? `${setFailed.msg} outcome=${setFailed.outcome} cause=${setFailed.cause}` : 'no agent.sandbox_set receipt',
    stored_sandboxes: storedSummary(),
  }, {
    'the declined tool result reached the model': denyDone.got,
    'the tool result says the sandbox was not changed because the operator did not allow it': /not changed/i.test(denyDone.answer)
      && /did not allow|not approved|declined/i.test(denyDone.answer),
    'the host logged the security edit declined from agents-tool': declined?.source === 'agents-tool',
    'nothing was applied': !appliedDuringDeny,
    'settings.json config.Security.sandboxes is unchanged': rowsEqual(afterDenyRows, initialRows) && rowIs(afterDenyRows, AGENT, 'container', IMAGE),
  });
  await ctx.shot('approval-os-denied');
  // Independent getter after Deny: still the saved container row, same revision.
  const second = await callGetter('sandbox_get after deny');
  const denyRead = parseJson(second.answer || '');
  stage('get-after-deny', {
    tool_result: second.answer,
    explicit: denyRead?.explicit,
    effective: denyRead?.effective,
    revision: denyRead?.revision,
    revision_same_as_initial: denyRead?.revision === initialRevision,
    tool_result_chars: (second.answer || '').length,
  }, {
    'the independent getter result reached the model': second.got,
    'sandbox_get still reports container alpine:3.21': denyRead?.standing_agent_id === AGENT
      && denyRead?.explicit?.agent === AGENT && denyRead?.explicit?.mode === 'container' && denyRead?.explicit?.image === IMAGE
      && denyRead?.effective?.mode === 'container' && denyRead?.effective?.image === IMAGE,
    'the configuration revision did not move backwards': Number.isInteger(denyRead?.revision) && denyRead.revision >= initialRevision,
  });
  // 3. The same request, allowed: os is applied, read back and stored.
  const allowAsk = await sendSetter('os allow card', osRequest);
  const allowApprovals = await buttonCount('Approve this action');
  stage('os-card-allow', {
    card_shown: allowAsk.cardSeen,
    card_title: allowAsk.title,
    card_details: allowAsk.exactText,
    approve_button: allowApprovals,
  }, {
    'the same request raised a new Ask card': allowAsk.cardSeen && (await cardsShown()) > allowAsk.cardsBefore,
    'the card still names the agent, the prior container image and the proposed host OS change': allowAsk.text.includes(AGENT)
      && isContainer(sides(allowAsk.exactText)?.from) && isHostOs(sides(allowAsk.exactText)?.to) && oneChange(allowAsk.exactText),
    'the operator reads the identical exact change text as the declined card': allowAsk.exactText.length > 0
      && allowAsk.exactText === denyAsk.exactText,
    'the card offers Approve this action': allowApprovals > 0,
  });
  await ctx.shot('approval-os-allow-card');
  await answerCard('Approve this action');
  const allowDone = await finishSetter(allowAsk, 'os allow');
  const osRead = parseJson(allowDone.answer || '');
  const osLogs = ctx.log.after(allowAsk.mark);
  const osApproved = osLogs.find((r) => r.msg === 'security edit approved') || null;
  const osCommitted = osLogs.find((r) => r.msg === 'security settings committed') || null;
  const osApplied = osLogs.find((r) => r.msg === 'agent.sandbox_set applied') || null;
  const afterOsRows = storedRows();
  stage('os-applied', {
    tool_result: allowDone.answer,
    approval_receipt: osApproved ? `source=${osApproved.source} command_id=${osApproved.command_id}` : 'no security edit approved receipt',
    commit_receipt: osCommitted ? `source=${osCommitted.source} resulting_revision=${osCommitted.resulting_revision} sandboxes=${osCommitted.sandboxes}` : 'no security settings committed receipt',
    set_receipt: osApplied ? `outcome=${osApplied.outcome} effective_mode=${osApplied.effective_mode} revision=${osApplied.revision}` : 'no agent.sandbox_set applied receipt',
    stored_sandboxes: storedSummary(),
  }, {
    'the allowed tool result reached the model': allowDone.got,
    'the setter reply reports the explicit and effective os sandbox for the agent': osRead?.standing_agent_id === AGENT
      && osRead?.explicit?.agent === AGENT && osRead?.explicit?.mode === 'os' && !osRead?.explicit?.image
      && osRead?.effective?.mode === 'os',
    'the reply has no consumer errors': !osRead?.consumer_errors?.length,
    'the reply revision moved forward': Number.isInteger(osRead?.revision) && osRead.revision > initialRevision,
    'the host logged the approved agents-tool Security edit and the applied set': osApproved?.source === 'agents-tool'
      && osApplied?.outcome === 'applied' && osApplied?.effective_mode === 'os',
    'settings.json holds the os row and leaves other rows alone': rowIs(afterOsRows, AGENT, 'os')
      && rowsEqual(otherRows(afterOsRows, AGENT), otherRows(initialRows, AGENT)),
  });
  await ctx.shot('approval-os-applied');
  // Fresh readback of the applied OS sandbox.
  const third = await callGetter('sandbox_get after os');
  const osGetterRead = parseJson(third.answer || '');
  stage('get-after-os', {
    tool_result: third.answer,
    explicit: osGetterRead?.explicit,
    effective: osGetterRead?.effective,
    revision: osGetterRead?.revision,
  }, {
    'the fresh readback reached the model': third.got,
    'sandbox_get reports explicit and effective os after Allow': osGetterRead?.standing_agent_id === AGENT
      && osGetterRead?.explicit?.agent === AGENT && osGetterRead?.explicit?.mode === 'os' && !osGetterRead?.explicit?.image
      && osGetterRead?.effective?.mode === 'os',
    'the fresh readback is at or past the applied revision': Number.isInteger(osGetterRead?.revision) && osGetterRead.revision >= osRead?.revision,
  });
  // 4. Restore container alpine:3.21 under its own explicit Allow.
  const restoreRequest = { action: 'sandbox_set', standing_agent_id: AGENT, sandbox_mode: 'container', sandbox_image: IMAGE };
  const restoreAsk = await sendSetter('restore card', restoreRequest);
  const restoreApprovals = await buttonCount('Approve this action');
  stage('restore-card', {
    card_shown: restoreAsk.cardSeen,
    card_title: restoreAsk.title,
    card_details: restoreAsk.exactText,
    approve_button: restoreApprovals,
  }, {
    'the restore request raised a new Ask card': restoreAsk.cardSeen && (await cardsShown()) > restoreAsk.cardsBefore,
    'the card names the agent, the prior host OS sandbox and the proposed container image': restoreAsk.text.includes(AGENT)
      && isHostOs(sides(restoreAsk.exactText)?.from) && isContainer(sides(restoreAsk.exactText)?.to) && oneChange(restoreAsk.exactText),
    'the card offers Approve this action': restoreApprovals > 0,
  });
  await ctx.shot('approval-restore-card');
  await answerCard('Approve this action');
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
    'the setter reply reports the explicit and effective container alpine:3.21 for the agent': restoreRead?.standing_agent_id === AGENT
      && restoreRead?.explicit?.agent === AGENT && restoreRead?.explicit?.mode === 'container' && restoreRead?.explicit?.image === IMAGE
      && restoreRead?.effective?.mode === 'container' && restoreRead?.effective?.image === IMAGE,
    'the reply has no consumer errors': !restoreRead?.consumer_errors?.length,
    'the reply revision moved forward': Number.isInteger(restoreRead?.revision) && restoreRead.revision > osRead?.revision,
    'the host logged the approved agents-tool Security edit and the applied set': restoreApproved?.source === 'agents-tool'
      && restoreApplied?.outcome === 'applied' && restoreApplied?.effective_mode === 'container',
    'settings.json restored the container row and leaves other rows alone': rowIs(afterRestoreRows, AGENT, 'container', IMAGE)
      && rowsEqual(otherRows(afterRestoreRows, AGENT), otherRows(initialRows, AGENT)),
  });
  await ctx.shot('approval-restore-applied');
  // Fresh readback and stored row after the restore.
  const fourth = await callGetter('sandbox_get final');
  const finalRead = parseJson(fourth.answer || '');
  stage('get-final', {
    tool_result: fourth.answer,
    explicit: finalRead?.explicit,
    effective: finalRead?.effective,
    revision: finalRead?.revision,
    stored_sandboxes: storedSummary(),
  }, {
    'the fresh readback after restore reached the model': fourth.got,
    'sandbox_get reports container alpine:3.21 again': finalRead?.standing_agent_id === AGENT
      && finalRead?.explicit?.agent === AGENT && finalRead?.explicit?.mode === 'container' && finalRead?.explicit?.image === IMAGE
      && finalRead?.effective?.mode === 'container' && finalRead?.effective?.image === IMAGE,
    'the fresh readback is at or past the restored revision': Number.isInteger(finalRead?.revision) && finalRead.revision >= restoreRead?.revision,
    'settings.json still holds the restored container row': rowIs(storedRows(), AGENT, 'container', IMAGE),
  });
  await ctx.shot('approval-get-final');
}
