// usage: node netlog_hosts.mjs NETLOG.json [DATA_ROOT]
//        node netlog_hosts.mjs NETLOG.json --trace URL_SUBSTRING   (events of matching requests)
// Lists every URL request start (host + path), host-resolver lookup and socket
// connect in a Chromium NetLog with counts, then the top-level folders that
// appeared under DATA_ROOT (Chromium component and data folders).
import fs from 'node:fs';
import path from 'node:path';

const [, , logFile, root] = process.argv;
let text = fs.readFileSync(logFile, 'utf8');
let log;
try { log = JSON.parse(text); } catch {
  // an unclean exit leaves the JSON unterminated; close it
  text = text.replace(/,\s*$/, '') + ']}';
  log = JSON.parse(text);
}
const types = log.constants.logEventTypes;
const name = Object.fromEntries(Object.entries(types).map(([k, v]) => [v, k]));
if (root === '--trace') {
  const src = Object.fromEntries(Object.entries(log.constants.logSourceType).map(([k, v]) => [v, k]));
  const ids = new Set();
  for (const e of log.events) if (name[e.type] === 'URL_REQUEST_START_JOB' && (e.params?.url || '').includes(process.argv[4])) ids.add(e.source.id);
  for (const e of log.events) if (ids.has(e.source.id)) console.log(src[e.source.type], e.source.id, name[e.type], e.phase, JSON.stringify(e.params || {}).slice(0, 500));
  process.exit(0);
}
const reqs = new Map(), dns = new Map(), conns = new Map();
const bump = (m, k) => m.set(k, (m.get(k) || 0) + 1);
for (const e of log.events) {
  const t = name[e.type], p = e.params || {};
  if (t === 'URL_REQUEST_START_JOB' && p.url) {
    const u = new URL(p.url);
    bump(reqs, `${u.protocol}//${u.host}${u.pathname}`);
  } else if (t === 'HOST_RESOLVER_MANAGER_JOB' && p.host) {
    bump(dns, p.host);
  } else if (t === 'TCP_CONNECT_ATTEMPT' || t === 'QUIC_SESSION') {
    if (p.address || p.host) bump(conns, p.address || p.host);
  }
}
const dump = (title, m) => {
  console.log(`\n## ${title} (${m.size} distinct, ${[...m.values()].reduce((a, b) => a + b, 0)} total)`);
  for (const [k, v] of [...m].sort((a, b) => b[1] - a[1])) console.log(`${String(v).padStart(5)}  ${k}`);
};
console.log(`netlog events: ${log.events.length}`);
dump('URL requests started (scheme//host/path)', reqs);
dump('DNS lookups', dns);
dump('Socket connect attempts / QUIC sessions', conns);
if (root) {
  console.log('\n## folders under data root');
  const walk = (d, depth) => {
    for (const n of fs.readdirSync(d, { withFileTypes: true })) {
      if (!n.isDirectory()) continue;
      console.log(`${'  '.repeat(depth)}${n.name}`);
      if (depth < 1) walk(path.join(d, n.name), depth + 1);
    }
  };
  walk(root, 0);
}
