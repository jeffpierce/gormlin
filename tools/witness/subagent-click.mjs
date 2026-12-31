// A subagent browses in an invisible browser of its own. Its first action on a page that fades in is a click: the page
// must count it, and the text it then types must arrive and be read back whole (gormlin_bugs:838, the same faults as in
// the agent's own tab). The page says what it got through its own beacon, independent of the host.
import fs from 'node:fs';
import http from 'node:http';
import { sendPrompt, report, untilTrue } from './scenarios.mjs';

const TEXT = 'Grüße aus Zürich, größte Freude 🎉';
const PAGE = `<!doctype html><meta charset="utf-8"><title>subagent</title><style>:root{color-scheme:dark}
  @keyframes in{from{opacity:0}to{opacity:1}} body{animation:in 1.5s}</style><button id="go">Go</button><textarea id="note"></textarea><script>
  let n = 0, clicks = 0;
  const tell = () => navigator.sendBeacon('/state', JSON.stringify({ n: ++n, clicks, note: document.getElementById('note').value }));
  document.getElementById('go').onclick = () => { clicks++; tell(); };
  document.getElementById('note').oninput = tell;</script>`;

export async function subagentClick(ctx) {
  let state = { n: 0, clicks: 0, note: '' };
  const server = http.createServer(async (req, res) => {
    let body = '';
    for await (const chunk of req.setEncoding('utf8')) body += chunk;
    if (req.url === '/state') { const got = JSON.parse(body); if (got.n > state.n) state = got; return res.end(); }
    res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }).end(PAGE);
  });
  await new Promise((up) => server.listen(0, '127.0.0.1', up));
  const t0 = ctx.log.mark();
  const results = () => fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean)
    .map((l) => { try { return JSON.parse(l); } catch { return {}; } }).filter((r) => r.kind === 'tool-result' && /^call_wit_browser_/.test(r.for || ''));
  const browser = (args) => ({ name: 'browser', args });
  const child = [browser({ action: 'navigate', url: `http://127.0.0.1:${server.address().port}/` }),
    browser({ action: 'click_selector', selector: '#go' }), browser({ action: 'type_into_selector', selector: '#note', text: TEXT }), browser({ action: 'screenshot' })];
  await sendPrompt(ctx, `WITNESS_CALLS ${JSON.stringify([{ name: 'spawn_agent', args: { standing_agent_id: process.env.WITNESS_AGENT || 'agent:prime:main', title: 'witness subagent click', input: `WITNESS_CALLS ${JSON.stringify(child)}` } }])}`);
  await untilTrue(() => results().length >= child.length, 60000, 'the subagent made its browser calls').catch(() => {});
  await untilTrue(() => state.note === TEXT, 3000, 'the page').catch(() => {}); // its last word may still be on its way
  server.close();
  await ctx.shot('subagent-click-after');
  const told = results().map((r) => r.content.replace(/\s+/g, ' ').replace(/^SECURITY FRAME.*?BEGIN UNTRUSTED CONTENT \[[^\]]*\]/, ''));
  told.forEach((t, i) => console.log(`subagent was told ${i + 1}: ${t.slice(0, 400)}`));
  report(ctx, 'subagent-click', t0, { page_clicks: state.clicks, page_note: state.note }, {
    'the page counted one click': state.clicks === 1,
    'the page holds the whole text': state.note === TEXT,
    'the subagent read the whole text back': (told[2] || '').includes(`"readback":"${TEXT}"`),
  });
}