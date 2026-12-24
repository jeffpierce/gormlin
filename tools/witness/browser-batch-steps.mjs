// The batch checks of tools/witness/browser-batch.mjs, points 1 to 7.
import fs from 'node:fs';
import path from 'node:path';
import { sleep } from './lib.mjs';
import { untilTrue } from './scenarios.mjs';

const rowsOf = (page) => page.locator('.toolCallRowGroup[data-row-kind=tool]');
const beacon = (what) => `(navigator.sendBeacon('/event?${what}'), '${what}')`;
const receipts = (records) => records.filter(r => r.msg === 'browser batch').map(({ steps_requested, steps_run, steps_done, cause, effect, elapsed_ms }) => ({ steps_requested, steps_run, steps_done, cause, effect, elapsed_ms }));

export async function basic(k) {
  const { w, check, note, same, lane, go, batch, step, click, run, browserCall, answers, images, texts, lastText, batchOf, batchText, statuses, ROWS } = k;
  // 1. Five rows, saved and read back. Digits and spaces: the Linux build types no other character (checked below).
  const want = ROWS.map(n => ({ text: `${n}0 ${n * 7}`, choice: n % 2 ? 'red' : 'blue', checked: n !== 3 }));
  const fill = ROWS.flatMap(n => [step('type_into_selector', { selector: '#t' + n, text: want[n - 1].text }),
    step('select_option', { selector: '#s' + n, option_text: want[n - 1].choice === 'red' ? 'Red' : 'Blue' }), ...(want[n - 1].checked ? [click('#c' + n)] : [])]);
  const steps = [...fill, click('#save'), step('read_page', { selector: '#saved' })];
  lane('fill', ...go(w.site.url('/form'), /Form page/), batch(...steps));
  const before = await rowsOf(w.page).count();
  await w.say('fill');
  await sleep(500);
  const asked = fs.readFileSync(path.join(k.evidence, 'mock-model.jsonl'), 'utf8').trim().split('\n').map(r => JSON.parse(r)).filter(r => r.lane === 'fill' && r.call).length;
  const mine = rowsOf(w.page).filter({ hasText: `Did ${steps.length} of ${steps.length} steps on the page` });
  check('1 the server got exactly the five rows, once', same(w.site.saves, [want]), w.site.saves);
  check('1 the result lists every step as done', same(statuses('fill'), steps.map(() => 'done')) && batchOf('fill').steps.every((s, i) => s.action === steps[i].action && s.index === i), batchText('fill'));
  check('1 the read step returns what the page said', batchText('fill').includes('Saved 5 rows'), batchText('fill').slice(-600));
  check('1 the chat shows one row for the batch', await mine.count() === 1 && await rowsOf(w.page).count() - before === asked, { batchRows: await mine.count(), newRows: await rowsOf(w.page).count() - before, asked });
  note('1 the row reads', await mine.allInnerTexts());
  await mine.scrollIntoViewIfNeeded().catch(() => {});
  await w.shot('row');
  w.screen('row');
  await mine.locator('.toolCallRow__toggle').click();
  await w.shot('row-open');
  await mine.locator('.toolCallRow__toggle').click();

  lane('letters', ...go(w.site.url('/form'), /Form page/), browserCall('type_into_selector', { selector: '#t1', text: 'abc' }), browserCall('evaluate', { script: "'typed=[' + document.getElementById('t1').value + ']'" }));
  await w.say('letters');
  check('1 a single call types letters (not a batch)', lastText('letters').includes('typed=[abc]'), { said: texts('letters').at(-2), field: /typed=\[.*?\]/.exec(lastText('letters'))?.[0] });

  // 2 and 5. Scroll and screenshot.
  const where = '"scrollY=" + Math.round(scrollY)';
  lane('scroll', ...go(w.site.url('/tall'), /Tall page/), browserCall('evaluate', { script: where }), batch(step('scroll', { direction: 'down', amount: 700 }), run(where)), browserCall('evaluate', { script: where }));
  await w.say('scroll');
  const y = (text) => Number(/scrollY=(\d+)/.exec(text)?.[1] ?? NaN);
  const [y0, y1, y2] = [texts('scroll').at(-3), batchText('scroll').split('actions[1]').at(-1), lastText('scroll')].map(y);
  check('2 a scroll step moves the page', y0 === 0 && y1 > 0 && y2 >= y1, { before: y0, inBatch: y1, after: y2, statuses: statuses('scroll') });
  lane('scroll-single', ...go(w.site.url('/tall'), /Tall page/), browserCall('scroll', { direction: 'down', amount: 700 }), browserCall('evaluate', { script: where }));
  await w.say('scroll-single');
  const said = (text) => /Scrolled[^"]*/.exec(text)?.[0];
  note('2 scrollY before, in the batch after 700 px, and after it', { y: [y0, y1, y2], stepSays: said(batchText('scroll')), singleCallSays: said(texts('scroll-single').at(-2)), singleCallY: y(lastText('scroll-single')) });
  lane('picture', ...go(w.site.url('/tall'), /Tall page/), batch(run('1+1'), step('screenshot'), run('2+2')));
  await w.say('picture');
  check('5 a screenshot step reaches the model as an image', images.get('picture')?.length === 1 && same(statuses('picture'), ['done', 'done', 'done']), { images: images.get('picture')?.length, statuses: statuses('picture') });

  // 3. An element that comes late, one that never comes, and a dialog.
  let mark = w.log.mark();
  lane('late', ...go(w.site.url('/late'), /Late page/), batch(click('#start'), click('#late'), run(beacon('after=late'))));
  await w.say('late');
  await sleep(500);
  // The page adds the button 2 s after the first click, so the batch takes that long, and less than the whole 5 s wait.
  const came = receipts(w.log.after(mark));
  check('3 a step waits for a late element and works', same(statuses('late'), ['done', 'done', 'done']) && same(w.site.events.slice(-2), ['late=clicked', 'after=late'])
    && came.length === 1 && came[0].elapsed_ms > 1900 && came[0].elapsed_ms < 5000, { statuses: statuses('late'), events: w.site.events.slice(-2), receipt: came });
  note('3 the batch with the late element', came);
  mark = w.log.mark();
  lane('never', ...go(w.site.url('/late'), /Late page/), batch(run(beacon('never=before')), click('#nowhere'), run(beacon('never=after')), step('read_page')));
  await w.say('never');
  await sleep(500);
  const ended = receipts(w.log.after(mark)); // the whole batch: the 5 s wait and the two short steps
  check('3 a step on a missing element fails after about 5 s and the later steps do not run', same(statuses('never'), ['done', 'failed', 'not_run', 'not_run'])
    && ended.length === 1 && ended[0].elapsed_ms > 4900 && ended[0].elapsed_ms < 7000 && w.site.events.includes('never=before') && !w.site.events.includes('never=after'), { text: batchText('never').slice(0, 1200), ended });
  note('3 what the model reads', { message: batchOf('never')?.message, step: batchOf('never')?.steps[1], ended });
  lane('dialog', ...go(w.site.url('/dialog'), /Dialog page/), batch(click('#ask'), run(beacon('dialog=after')), step('read_page')), browserCall('list_tabs'),
    browserCall('handle_dialog', { dialog_action: 'accept' }), browserCall('read_page'));
  await w.say('dialog');
  await sleep(500);
  check('3 a confirm dialog stops the batch, and accepting it goes on', statuses('dialog')?.[1] !== 'done' && statuses('dialog')?.[2] === 'not_run' && !w.site.events.includes('dialog=after')
    && w.site.events.includes('confirm=true') && lastText('dialog').includes('Dialog page'), { batch: batchText('dialog').slice(0, 1200), events: w.site.events.slice(-3), last: lastText('dialog').slice(0, 300) });
  note('3 the dialog batch', { steps: batchOf('dialog')?.steps, whole: batchOf('dialog') ? undefined : batchText('dialog') });

  // 6, a long batch: before any rule exists. The number of steps has no limit; it was 20 once.
  const many = Array.from({ length: 21 }, (_, i) => 'many=' + i);
  lane('many', ...go(w.site.url('/form'), /Form page/), batch(...many.map(what => run(beacon(what)))));
  await w.say('many');
  await sleep(500);
  const ran = w.site.events.filter(e => e.startsWith('many='));
  check('6 a batch of 21 steps runs every step once', same(statuses('many'), many.map(() => 'done')) && same([...ran].sort(), [...many].sort()), { text: batchText('many').slice(0, 1200), ran });
}

// 4. A click that follows a link in the middle of a batch, and a script right after it.
export async function race(k) {
  const { w, check, note, lane, go, until, batch, click, run, browserCall, batchOf, batchText, lastText, evidence } = k;
  const rounds = [];
  for (const delay of [0, 300]) for (let n = 1; n <= 20; n++) {
    const name = `race-${delay}-${n}`, round = `${delay}-${n}`;
    const script = `(function(){document.documentElement.dataset.marker='${round}';navigator.sendBeacon('/mark?round=${round}&at='+location.pathname);return 'marker at '+location.pathname;})()`;
    lane(name, ...go(w.site.url(`/first?round=${round}&delay=${delay}`), new RegExp('First page ' + round)), batch(click('#next'), run(script)),
      until(browserCall('read_page'), new RegExp('Second page ' + round), 20), browserCall('evaluate', { script: `location.pathname + ' marker=' + document.documentElement.dataset.marker` }));
    await w.say(name);
    const [clicked, marked] = batchOf(name)?.steps ?? [];
    rounds.push({ delay, n, ranAt: w.site.marks.filter(m => m.round === round).map(m => m.at), onSecond: lastText(name).includes('marker=' + round), arrived: lastText(name).includes('/second'),
      click: clicked?.status, script: marked?.status, cause: marked?.cause, effect: marked?.effect, message: marked?.message, text: marked ? undefined : batchText(name) });
  }
  fs.writeFileSync(path.join(evidence, 'race.json'), JSON.stringify(rounds, null, 1));
  const tally = (delay) => {
    const count = {};
    for (const r of rounds.filter(r => r.delay === delay)) {
      const key = `marker on second page: ${r.onSecond}; script ran at: ${r.ranAt.join('+') || 'nowhere'}; click ${r.click}; script ${r.script}${r.cause ? ' ' + r.cause : ''}${r.effect ? ' effect ' + r.effect : ''}`;
      count[key] = (count[key] ?? 0) + 1;
    }
    return count;
  };
  note('4 the page that answers at once', tally(0));
  note('4 the page that answers after 300 ms', tally(300));
  check('4 every round reached the second page', rounds.length === 40 && rounds.every(r => r.arrived), rounds.filter(r => !r.arrived));
  check('4 a script that ran on the second page is never called done, and one that ran nowhere is never called done',
    rounds.every(r => (r.onSecond || r.ranAt.includes('/second') ? r.script === 'failed' && r.effect === 'unknown' : true) && (r.ranAt.length === 0 ? r.script !== 'done' : true)), rounds.filter(r => r.onSecond || !r.ranAt.length));
}

// 6. Rules on the browser's own actions, added in Admin.
export async function rulesPart(k) {
  const { w, check, note, same, lane, go, batch, step, click, run, answers, batchOf, batchText, statuses } = k;
  const form = go(w.site.url('/form'), /Form page/);
  const hit = async (id) => { await sleep(500); return w.site.events.includes(id + '=true'); };
  const reset = () => { w.site.events.length = 0; };
  await w.show('Chat'); // an Ask card over the shown page breaks the page's input on Linux (part files checks that)
  reset();
  await w.setRules(['browser.evaluate', '*', 'deny']);
  await w.shot('rule-deny-evaluate');
  lane('deny-evaluate', ...form, batch(click('#c1'), run(beacon('denied=ran')), click('#c2')));
  await w.say('deny-evaluate');
  check('6 Deny on browser.evaluate refuses that step and the later ones do not run', same(statuses('deny-evaluate'), ['done', 'refused', 'not_run']) && await hit('c1') && !await hit('c2')
    && !w.site.events.includes('denied=ran'), { text: batchText('deny-evaluate').slice(0, 1500), events: w.site.events });
  note('6 the refused step', batchOf('deny-evaluate')?.steps[1]);

  reset();
  await w.setRules(['browser.evaluate', '*', null], ['browser.click_selector', '*', 'ask']);
  const before = await w.cards();
  lane('ask-click', ...form, batch(step('type_into_selector', { selector: '#t1', text: '42' }), click('#c1'), run(beacon('ask=after'))));
  await w.start('ask-click');
  await w.card.waitFor({ timeout: 30000 });
  await w.shot('batch-ask-card');
  const held = !await hit('c1') && !w.site.events.includes('ask=after');
  note('6 the card', await w.card.innerText());
  await w.answer('Allow once');
  await w.replied('ask-click');
  check('6 Ask on browser.click_selector shows one card and Allow once goes on', held && await w.cards() - before === 1 && same(statuses('ask-click'), ['done', 'done', 'done'])
    && await hit('c1') && w.site.events.includes('ask=after'), { held, cards: await w.cards() - before, statuses: statuses('ask-click'), events: w.site.events });
  reset();
  lane('ask-click-no', ...form, batch(click('#c1'), run(beacon('no=after'))));
  await w.start('ask-click-no');
  await w.card.waitFor({ timeout: 30000 });
  await w.answer('Deny');
  await w.replied('ask-click-no');
  check('6 Deny on the card refuses the step and the later one does not run', same(statuses('ask-click-no'), ['refused', 'not_run']) && !await hit('c1') && !w.site.events.includes('no=after'), { text: batchText('ask-click-no').slice(0, 900), events: w.site.events });

  reset();
  await w.setRules(['browser.click_selector', '*', null], ['browser.batch', '*', 'deny']);
  lane('deny-batch', ...form, batch(click('#c1'), run(beacon('batch=ran'))), { tool: 'browser', args: { action: 'click_selector', selector: '#c2' } });
  await w.say('deny-batch');
  check('6 Deny on browser.batch refuses the whole call, and a single click still works', batchOf('deny-batch') === null && /DENIED/.test(batchText('deny-batch')) && !await hit('c1')
    && !w.site.events.includes('batch=ran') && await hit('c2'), { text: batchText('deny-batch'), events: w.site.events });
  note('6 the refused batch', batchText('deny-batch'));
  await w.shot('deny-batch-row');
  await w.setRules(['browser.batch', '*', null]);
}

// 7. Stop while a step waits for its element.
export async function stop(k) {
  const { w, check, note, lane, go, batch, step, click, run, answers } = k;
  w.site.events.length = 0;
  const mark = w.log.mark();
  lane('stopped', ...go(w.site.url('/form'), /Form page/), batch(click('#c1'), click('#nowhere'), click('#c2'), run(beacon('stop=after'))));
  await w.start('stopped');
  await untilTrue(() => w.site.events.includes('c1=true'), 30000, 'the batch began');
  await sleep(1200);
  await w.shot('stop-before');
  const pressed = Date.now();
  await w.page.getByRole('button', { name: 'Stop current chat' }).first().click();
  await untilTrue(() => receipts(w.log.after(mark)).length > 0, 10000, 'the batch ended');
  const took = Date.now() - pressed;
  await w.page.getByRole('button', { name: 'Stop current chat' }).first().waitFor({ state: 'detached', timeout: 15000 });
  await sleep(5500); // past the step's own wait: nothing may run late
  await w.shot('stop-after');
  const receipt = receipts(w.log.after(mark));
  check('7 Stop ends the call while the step waits', receipt.length === 1 && receipt[0].cause === 'stopped' && receipt[0].steps_run === 2 && receipt[0].steps_done === 1 && took < 2500
    && !w.site.events.includes('c2=true') && !w.site.events.includes('stop=after'), { took, receipt, events: w.site.events });
  note('7 Stop', { press_to_end_ms: took, receipt, row: await w.page.locator('.toolCallRowGroup[data-row-kind=tool]').last().innerText() });
  lane('after-stop', ...go(w.site.url('/form'), /Form page/), batch(run('6*7')));
  await w.say('after-stop');
  check('7 the browser works again after the Stop', k.statuses('after-stop')?.[0] === 'done', k.batchText('after-stop'));
}
