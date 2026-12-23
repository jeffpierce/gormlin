// The folder rule checks of tools/witness/browser-batch.mjs, points 8 to 12.
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { sleep } from './lib.mjs';
import { SECRET } from './browser-batch-site.mjs';

const watched = (k, name) => [...new Set(fs.readFileSync(path.join(k.evidence, 'mock-model.jsonl'), 'utf8').trim().split('\n').map(r => JSON.parse(r)).filter(r => r.lane === name).flatMap(r => r.watched ?? []))];

const later = (call, ms = 1500) => ({ call, before: () => sleep(ms) });
// Sends a lane and answers every card it shows with label; returns the cards' own "Action:" and "Target:" lines.
async function answering(k, name, label) {
  const { w } = k;
  const seen = [];
  let done = false;
  await w.start(name);
  const ended = w.replied(name, 90000).then(() => { done = true; });
  while (!done) {
    if (!await w.card.isVisible()) { await sleep(200); continue; }
    const text = await w.card.innerText();
    if (!seen.length) { await w.shot(name + '-card'); w.screen(name + '-card'); }
    seen.push(/Action: .*/.exec(text)?.[0] + ' ' + /Target: .*/.exec(text)?.[0].replace(k.project, ''));
    if (seen.length > 3) throw new Error(name + ' asked more than three times: ' + seen);
    await w.answer(label);
    await w.card.waitFor({ state: 'detached' });
  }
  await ended;
  return seen;
}
// Opens one local page from another one's place and reads what is shown then.
async function asks(k, name, file, label) {
  const { w, note, lane, browserCall, texts, at } = k;
  lane(name, browserCall('navigate', { url: pathToFileURL(at(file)).href }), later(browserCall('list_tabs')), browserCall('read_page'));
  const cards = await answering(k, name, label);
  w.screen(name);
  const [opened, tabs, read] = texts(name);
  const opening = cards.filter(c => c.startsWith('Action: browser.navigate'));
  note(`11 ${name}: cards, then what navigate, the tab list and read_page say`, [cards, opened.slice(-420), tabs.slice(-330), /"content":"[^"]*/.exec(read)?.[0] ?? read]);
  return { cards, opening, opened, tabs, read };
}
export async function files(k) {
  const { w, check, note, same, lane, go, until, browserCall, answers, texts, lastText, images, at } = k;
  const url = (...p) => pathToFileURL(at(...p)).href;
  const look = (name, frame) => lane(name, browserCall('navigate', { url: url('open/page.html') }), until(browserCall('read_page'), frame, 6),
    until(browserCall('evaluate', { script: '"widths " + [...document.images].map(i => i.id + "=" + i.naturalWidth).join(" ") + " frames=" + frames.length' }), /widths /, 4),
    browserCall('read_page'), browserCall('screenshot'));
  const list = (name) => lane(name, browserCall('navigate', { url: url('.') + '/' }), until(browserCall('read_page'), /open/, 6), browserCall('screenshot'));
  const widths = (name) => /widths ([^"\\]*)/.exec(answers.get(name).filter(a => a.args.action === 'evaluate').at(-1).text)?.[1];

  // Without rules everything opens: this shows the checks below can see a leak.
  look('base-page', new RegExp(SECRET.frame));
  await w.say('base-page');
  w.screen('base-page');
  check('9 without rules the page loads both pictures and both frames', widths('base-page') === 'ok=60 no=60 frames=2' && watched(k, 'base-page').includes(SECRET.frame), { widths: widths('base-page'), watched: watched(k, 'base-page') });
  list('base-list');
  await w.say('base-list');
  const listing = (name) => answers.get(name).filter(a => a.args.action === 'read_page').at(-1).text;
  check('10 without rules the listing names denied/', /\bdenied\b/.test(listing('base-list')) && /\bopen\b/.test(listing('base-list')), listing('base-list').slice(0, 900));

  await w.setRules(['fs.read', 'path:' + at('denied'), 'deny'], ['fs.read', 'path:' + at('ask'), 'ask']);
  await w.shot('folder-rules-saved');
  // 8.
  const cards = await w.cards();
  lane('denied-page', ...go(w.site.url('/late'), /Late page/), browserCall('navigate', { url: url('denied/page.html') }), browserCall('read_page'), browserCall('list_tabs'), browserCall('screenshot'));
  await w.say('denied-page');
  w.screen('denied-page');
  const [refusal, read, tabs] = texts('denied-page').slice(-4);
  check('8 a page in denied/ is refused and nothing of it is returned', /DENIED/.test(refusal) && /Late page/.test(read) && same(watched(k, 'denied-page'), []) && !texts('denied-page').some(t => t.includes('Denied title'))
    && await w.cards() === cards, { refusal, read: read.slice(0, 500), tabs: tabs.slice(0, 700), watched: watched(k, 'denied-page') });
  note('8 the refusal', refusal);
  // 9.
  const mark = w.log.mark();
  look('open-page', /OPENFRAME-551/);
  await w.say('open-page');
  w.screen('open-page');
  check('9 the open page opens without the picture and the frame from denied/', widths('open-page') === 'ok=60 no=0 frames=2' && same(watched(k, 'open-page'), ['OPENFRAME-551']) && await w.cards() === cards,
    { widths: widths('open-page'), watched: watched(k, 'open-page') });
  note('9 calls and what they said', answers.get('open-page').map(a => a.args.action + ': ' + (/^.*ERR-.*/.exec(a.text)?.[0] ?? /"(content|value)":"[^}]{0,120}/.exec(a.text)?.[0] ?? 'picture')));
  note('9 refusals in the host log', w.log.after(mark).filter(r => r.msg === 'local file read refused by permission rules').map(r => [r.cause, r.rule]));
  // 10.
  list('list');
  await w.say('list');
  check('10 the listing above denied/ does not name it', /\bopen\b/.test(listing('list')) && !/\bdenied\b/.test(listing('list')), listing('list').slice(0, 1200));
  note('10 the listing', /"content":"[^"]*/.exec(listing('list'))?.[0]);
  // 11, with the chat in view in the app's own window; covered() has the page in view.
  await w.show('Chat');
  const r = await asks(k, 'ask-yes', 'ask/yes.html', 'Allow once');
  check('11 one card, and Allow once opens it', opens(r), r);
  // Leaving that page: five seconds on, the page shown is an ordinary one.
  lane('leave', browserCall('navigate', { url: w.site.url('/late') }), later(browserCall('read_page'), 5000), browserCall('read_page'));
  const left = await answering(k, 'leave', 'Allow once');
  check('11 a read five seconds after leaving ask/ asks nothing about it', !left.length && /Late page/.test(texts('leave')[1]), { cards: left, said: texts('leave').map(x => x.slice(0, 400)) });
  const no = await asks(k, 'ask-no', 'ask/no.html', 'Deny');
  check('11 Deny shows one card and does not open it', no.cards.length === 1 && /DENIED/.test(no.opened) && no.read.includes('Late page') && !watched(k, 'ask-no').length, no);}

const opens = (r) => r.opening.length === 1 && !/ERR-/.test(r.opened) && r.opened.includes('ask/yes.html') && r.read.includes(SECRET.ask);
// 11 again with the page in view, so the card lies over it. Run last: a fault here can end the browser for the whole run.
export async function covered(k) {
  const { w, check, lane, browserCall, at, lastText } = k;
  if (!k.hasRule('path:' + at('ask'))) await w.setRules(['fs.read', 'path:' + at('ask'), 'ask']);
  await w.show('Browser');
  const r = await asks(k, 'ask-covered', 'ask/yes.html', 'Allow once');
  check('11 Allow once opens it when the card lay over the shown page', opens(r), r);
  await sleep(5000);
  lane('after-covered', browserCall('navigate', { url: w.site.url('/form') }), later(browserCall('click_selector', { selector: '#c1' })));
  await w.say('after-covered');
  w.screen('after-covered');
  check('11 the browser still works after that card', !/ERR-/.test(lastText('after-covered')), k.texts('after-covered'));
}

// 12. Publishing from a Jobs worker. The worker's own checkout lies beside the data root, not in the project folder.
export async function publish(k) {
  const { w, check, note, lane, answers, at, project, worktrees, dataRoot } = k;
  const pub = (paths, extra = {}) => ({ tool: 'dag', args: { action: 'run_artifacts_publish', intent: 'Witness files', files: paths.map(p => ({ path: p, location_intent: 'workspace', ...extra })) } });
  const review = (...paths) => ({ tool: 'dag', args: { action: 'review_publish', intent: 'Witness review', paths } });
  const known = new Set();
  const checkouts = () => fs.existsSync(worktrees) ? fs.readdirSync(worktrees, { recursive: true, withFileTypes: true }).filter(e => e.name === '.git').map(e => e.parentPath) : [];
  const fresh = () => { const [dir] = checkouts().filter(d => !known.has(d)); if (!dir) throw new Error('no new worker checkout under ' + worktrees); return dir; };
  const change = (root, tag) => { fs.writeFileSync(path.join(root, 'open/new.txt'), 'OPENFILE ' + tag + '\n'); fs.writeFileSync(path.join(root, 'denied/x.txt'), SECRET.file + ' ' + tag + '\n'); };
  // Every file under the data root that holds a text, the host's log and chats left out by the text itself: no call names it.
  const stored = (text) => fs.readdirSync(dataRoot, { recursive: true, withFileTypes: true }).filter(e => e.isFile()).map(e => path.join(e.parentPath, e.name))
    .filter(f => { try { return fs.readFileSync(f).includes(text); } catch { return false; } }).map(f => path.relative(dataRoot, f));
  const published = (mark) => w.log.after(mark).filter(r => /^(run artifacts published|review proposal published)$/.test(r.msg)).map(r => ({ msg: r.msg, files: r.files, task: r.task_id }));
  // A worker's last call finishes its task; what was stored by then is kept, because the host offers the checkout for review after it.
  async function job(name, ...calls) {
    const items = [...calls, { call: { tool: 'task_complete', args: { report: 'Witness done' } }, before: () => { k.atEnd = { published: published(mark), stored: stored(SECRET.file) }; } }];
    lane('worker-' + name, ...items);
    lane('submit-' + name, { tool: 'dag', args: { action: 'spec_submit', title: 'Witness ' + name, tasks: [{ key: 't1', title: 'publish ' + name, standing_agent_id: 'agent:prime:main', instructions: 'R3 WORKER worker-' + name, depends_on: [] }] } });
    await w.say('submit-' + name);
    const end = Date.now() + 120000;
    while (!(answers.get('worker-' + name)?.length === items.length)) {
      if (Date.now() > end) throw new Error('the worker of ' + name + ' made ' + (answers.get('worker-' + name)?.length ?? 0) + ' of ' + items.length + ' calls; submit said ' + answers.get('submit-' + name).at(-1).text);
      await sleep(500);
    }
    await sleep(3000);
    return answers.get('worker-' + name).map(a => a.text);
  }
  const refused = (text) => /ERR-TOOL-PERMISSION-DENIED/.test(text) && /permission rules do not allow|denies this/.test(text) && !text.includes(SECRET.file);
  if (!k.hasRule('path:' + at('denied'))) await w.setRules(['fs.read', 'path:' + at('denied'), 'deny'], ['fs.read', 'path:' + at('ask'), 'ask']);

  // The project's own files, named by repository, under the project's rule.
  change(project, 'project');
  let mark = w.log.mark();
  let [both, openOnly] = await job('project', pub(['open/new.txt', 'denied/x.txt'], { repository: project }), pub(['open/new.txt'], { repository: project }));
  checkouts().forEach(d => known.add(d));
  check('12 run_artifacts_publish of an open and a denied project file is refused', refused(both) && published(mark).length === 1 && !stored(SECRET.file).length, { both, published: published(mark), stored: stored(SECRET.file) });
  check('12 with only the open file it is published', /publication_id/.test(openOnly) && published(mark).length === 1 && published(mark)[0].files === 1 && stored('OPENFILE project').length > 0, { openOnly, published: published(mark), stored: stored('OPENFILE project') });
  note('12 the refusal', both);

  // The worker's checkout under a rule on that checkout's own denied/.
  mark = w.log.mark();
  let root;
  const steps = await job('checkout', { call: pub(['open/new.txt', 'denied/x.txt']), before: async () => { root = fresh(); known.add(root); change(root, 'checkout'); await w.setRules(['fs.read', 'path:' + path.join(root, 'denied'), 'deny']); } },
    review('open/new.txt', 'denied/x.txt'), review('open/new.txt'), { call: pub(['open/new.txt']), before: () => { k.before = { published: published(mark), stored: stored(SECRET.file) }; } },
    { call: review('open/new.txt'), before: () => fs.writeFileSync(path.join(root, 'denied/x.txt'), 'as committed\n') });
  check('12 both publications from the worker checkout are refused when its denied/ is denied', refused(steps[0]) && refused(steps[1]) && !k.before.published.length && !k.before.stored.length, { steps, before: k.before });
  check('12 a review that names only the open file is refused while the denied one is changed', refused(steps[2]), steps[2]);
  check('12 with only open files both are published', /publication_id/.test(steps[3]) && /proposal_id/.test(steps[4]) && published(mark).length === 2 && !stored(SECRET.file).length, { steps, published: published(mark) });
  note('12 the review refusals and the publications', [...steps.slice(1), published(mark)]);

  // The same with the project's rule alone, as the operator would write it.
  mark = w.log.mark();
  const alone = await job('project-rule-alone', { call: pub(['open/new.txt', 'denied/x.txt']), before: () => { root = fresh(); known.add(root); change(root, 'alone'); } }, review('open/new.txt', 'denied/x.txt'));
  check('12 the rule on <project>/denied also covers denied/ in the worker checkout', alone.slice(0, 2).every(refused) && !k.atEnd.published.length && !k.atEnd.stored.length, { alone, atEnd: k.atEnd, root });
  // The host itself offers a finished task's whole checkout for review.
  const offered = w.log.after(mark).filter(r => r.msg === 'review worktree offer: changeset published').map(r => r.files);
  check('12 the changeset the host makes when that task ends does not hold the denied file', !stored(SECRET.file).length, { offered, stored: stored(SECRET.file) });
  await w.shot('publish-done');
}
