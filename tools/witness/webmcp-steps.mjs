// The checks of tools/witness/webmcp.mjs, one function for each of its parts 1 to 6.
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { sleep } from './lib.mjs';
import { untilTrue, untilLine } from './scenarios.mjs';

export function siteToolParts(k) {
  const { site, page, app, dialog, ruled, localPage, TOOL, VALUE, check, note, lane, list, call, until, go, browserCall, said, short, answers, grant,
    shot, screen, show, shown, start, replied, turnEnded, logged, decided, asked, answer, quiet, forget, setRule, ordinary, sentAt } = k;
  return {
    async 1() {
      lane('once', go(ordinary), until(list, new RegExp(TOOL)), call('first'), browserCall('read_page'));
      const text = await asked('once');
      screen('once-question');
      check('1 the question names the site, the tool and what is sent, and the page has not run it', text.includes(site.origin) && text.includes(TOOL) && text.includes('first') && !site.ran.length, { ran: site.ran, text: short(text) });
      await answer('once', 'Allow once');
      await show('Browser');
      screen('once-page');
      check('1 webmcp_list gave the model the tool', said('once', 'webmcp_list').includes(TOOL), short(said('once', 'webmcp_list')));
      check('1 Allow once: the page ran the tool and shows it, and the model got its value', String(site.ran) === 'first' && said('once', 'webmcp_call').includes(VALUE) && /runs: 1\b/.test(said('once', 'read_page')) && said('once', 'read_page').includes('note first'),
        { ran: site.ran, call: said('once', 'webmcp_call').slice(-330), read: /runs: \d+/.exec(said('once', 'read_page'))?.[0] });
      check('1 the log has webmcp.consent.decided allow_once and nothing is remembered', decided().length === 1 && decided()[0].decision === 'allow_once' && decided()[0].grant_written === false && grant(site.origin) === null, { log: decided(), grant: grant(site.origin) });
      lane('once-more', call('second'));
      await asked('once-more');
      check('1 a second call asks again', site.ran.length === 1, { ran: site.ran, questions: await shown('consent') });
      await answer('once-more', 'Allow once');
    },
    async 2() {
      lane('always', call('always'));
      await asked('always');
      await answer('always', /^Always allow on/);
      check('2 Always allow: the tool ran and the grant is in settings.json', site.ran.at(-1) === 'always' && said('always', 'webmcp_call').includes(VALUE) && grant(site.origin) === 'allow', { ran: site.ran, grant: grant(site.origin), log: decided() });
      lane('always-more', call('unasked'));
      const silent = await quiet('always-more');
      check('2 a second call runs without a question', silent && site.ran.at(-1) === 'unasked' && said('always-more', 'webmcp_call').includes(VALUE) && decided()[0]?.source === 'stored_allow', { silent, ran: site.ran, log: decided() });
    },
    async 3() {
      await forget();
      check('3 Forget in Site tools removes the grant', grant(site.origin) === null, { grant: grant(site.origin) });
      const ran = site.ran.length;
      lane('deny', call('denied'));
      await asked('deny');
      await answer('deny', 'Deny');
      check('3 Deny: the page did not run the tool and the model got the refusal', site.ran.length === ran && /ERR-WEBMCP-DENIED/.test(said('deny', 'webmcp_call')) && said('deny', 'webmcp_call').includes('operator_deny'), { ran: site.ran, call: said('deny', 'webmcp_call').slice(-260), log: decided(), grant: grant(site.origin) });
      lane('deny-more', call('denied-again'));
      const silent = await quiet('deny-more');
      check('3 a second call is refused without a question', silent && site.ran.length === ran && said('deny-more', 'webmcp_call').includes('stored_deny'), { silent, ran: site.ran, call: said('deny-more', 'webmcp_call').slice(-260), log: decided() });
      await forget();
    },
    async 4() {
      const ran = site.ran.length;
      lane('wait', call('waited'));
      await asked('wait');
      await sleep(20000);
      const open = await dialog.isVisible() && !decided().length;
      await answer('wait', 'Allow once');
      check('4 the question is still open after 20 seconds and Allow once then runs the tool', open && site.ran.length === ran + 1 && said('wait', 'webmcp_call').includes(VALUE), { open, ran: site.ran, log: decided() });
      lane('stopped', call('stopped'));
      await asked('stopped');
      const stop = page.getByRole('button', { name: 'Stop current chat', includeHidden: true });
      const pointer = await stop.click({ timeout: 3000 }).then(() => 'pressed', (err) => /intercepts pointer events|not visible|not enabled|inert/.exec(err.message)?.[0] ?? short(err.message));
      if (pointer !== 'pressed') {
        note('4 the open question covers the chat\'s Stop button: a mouse press on it is refused, so the script presses it from code', { pointer });
        await stop.evaluate(b => b.click());
      }
      const closed = await dialog.waitFor({ state: 'detached', timeout: 15000 }).then(() => true, () => false);
      await untilLine({ log: app.log }, sentAt(), r => r.msg === 'unit.end' && r.unit_kind === 'message.turn', 20000);
      await shot('stopped');
      check('4 stopping the turn closes the question, the page did not run the tool, nothing is remembered', closed && turnEnded() && site.ran.length === ran + 1 && decided()[0]?.decision === 'none' && grant(site.origin) === null, { closed, ran: site.ran, log: decided(), grant: grant(site.origin) });
    },
    async 5() {
      const ran = site.ran.length;
      const before = await shown('consent');
      const mark = app.log.mark();
      lane('worker-tools', list, call('worker'), { tool: 'task_complete', args: { report: 'Witness done' } });
      lane('submit', { tool: 'dag', args: { action: 'spec_submit', title: 'Witness site tools', tasks: [{ key: 't1', title: 'use the site tools', standing_agent_id: 'agent:prime:main', instructions: 'R3 WORKER worker-tools', depends_on: [] }] } });
      await start('submit');
      await replied('submit');
      await untilTrue(() => (answers.get('worker-tools')?.length ?? 0) >= 2, 120000, 'the worker\'s two answers; submit said ' + short(answers.get('submit').at(-1).text));
      await sleep(3000);
      screen('worker');
      const refused = logged(/^webmcp action refused$/, mark).map(({ action, cause }) => ({ action, cause }));
      check('5 a worker\'s webmcp_list and webmcp_call are both refused', ['webmcp_list', 'webmcp_call'].every(a => said('worker-tools', a).includes('webmcp_list and webmcp_call are unavailable')), answers.get('worker-tools').slice(0, 2).map(a => short(a.text)));
      check('5 the log has webmcp action refused for each', String(refused.map(r => r.action)) === 'list,call', refused);
      check('5 the page did not run the tool and no question appeared', site.ran.length === ran && await shown('consent') === before && !logged(/^webmcp\.consent\.prompted$/, mark).length, { ran: site.ran, before, after: await shown('consent') });
      lane('own-list', list);
      await start('own-list');
      await replied('own-list');
      check('5 the operator\'s tab showed that page all along: the chat\'s own webmcp_list still gives the tool', said('own-list', 'webmcp_list').includes(TOOL) && said('own-list', 'webmcp_list').includes(site.origin), short(said('own-list', 'webmcp_list')));
    },
    // An agent with any folder rule on reading may not use the tools of a local page, whichever folder the rule names.
    // The app's window shows its Chat here: with the page in view, Linux refuses the second navigation of this part and then
    // every browser action (native_stage=page_input_shape_not_empty, internal/browser/cef/shim_linux_owner.c).
    async 6() {
      await show('Chat');
      const scope = 'path:' + ruled;
      const names = (text) => text.includes('file://') || text.includes('local-tool-page') || text.includes('Local tool page') || text.includes(path.basename(path.dirname(localPage)));
      const runs = (name) => /runs: \d+/.exec(said(name, 'read_page'))?.[0] ?? short(said(name, 'read_page'));
      lane('file-open', go(pathToFileURL(localPage).href), until(list, new RegExp(TOOL)), call('local'), browserCall('read_page'));
      await asked('file-open');
      await answer('file-open', 'Allow once');
      check('6 without a folder rule webmcp_list and webmcp_call work on the local page', said('file-open', 'webmcp_list').includes(TOOL) && said('file-open', 'webmcp_call').includes(VALUE) && runs('file-open') === 'runs: 1',
        { listed: said('file-open', 'webmcp_list').includes(TOOL), call: said('file-open', 'webmcp_call').slice(0, 200), read: runs('file-open') });
      const written = await untilLine({ log: app.log }, sentAt(), r => r.msg === 'webmcp.discovery.written' && r.origin?.includes('local-tool-page'), 25000);
      lane('sites-open', browserCall('webmcp_sites'));
      await quiet('sites-open');
      check('6 without a folder rule webmcp_sites names the local page', Boolean(written) && said('sites-open', 'webmcp_sites').includes('local-tool-page.html'), { written: written?.origin });

      await setRule(scope, 'deny');
      const before = { consent: await shown('consent'), card: await shown('card') };
      // Opened anew under the rule, so that nothing but the rule decides: a page opened before the rule existed is refused anyway.
      lane('file-ruled', go(pathToFileURL(localPage).href), until(browserCall('read_page'), /runs: 0/), list, call('ruled'), browserCall('webmcp_sites'), browserCall('read_page'));
      await start('file-ruled');
      const ended = replied('file-ruled').then(() => true);
      const asks = await Promise.race([ended.then(() => false), dialog.waitFor({ timeout: 60000 }).then(() => true, () => false)]);
      if (asks) { // a product that lets the call through asks here; answer, so the turn ends and the checks below can say so
        await shot('file-ruled-question');
        await dialog.getByRole('button', { name: 'Deny' }).click();
      }
      await ended;
      await shot('file-ruled');
      // Compared without the action's own name in front and the host's line of ids below.
      const [l, c] = ['webmcp_list', 'webmcp_call'].map(a => said('file-ruled', a).split('\nTool metadata (JSON): ')[0].replaceAll(a, 'webmcp_*'));
      const after = { consent: await shown('consent'), card: await shown('card') };
      check('6 with a Deny on another folder both are refused with one and the same answer', /ERR-/.test(l) && l === c, { list: short(l), call: short(c) });
      check('6 that answer names no tool and no address', /ERR-/.test(l + c) && ![l, c].some(x => x.includes(TOOL) || names(x)), { list: short(l), call: short(c) });
      check('6 no card and no question appeared, and the page did not run the tool', after.consent === before.consent && after.card === before.card && runs('file-ruled') === 'runs: 0', { before, after, read: runs('file-ruled') });
      const sites = said('file-ruled', 'webmcp_sites');
      check('6 webmcp_sites shows no local page', sites.includes('"sites":') && !names(sites), sites.slice(sites.indexOf('BEGIN UNTRUSTED')).slice(0, 1200));

      const ran = site.ran.length;
      lane('web-ruled', go(ordinary), until(list, new RegExp(TOOL)), call('web'));
      await asked('web-ruled');
      await answer('web-ruled', 'Allow once');
      check('6 with that rule in place both work on the web page', said('web-ruled', 'webmcp_list').includes(TOOL) && said('web-ruled', 'webmcp_call').includes(VALUE) && site.ran.length === ran + 1, { ran: site.ran });
      await setRule(scope, null);
    },
  };
}
