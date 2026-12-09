#!/usr/bin/env node
// Print the p2a receipts from every host log segment of a data root (rotated .gz segments, then the live file),
// in file order, one compact line each. The scenario reads only the live file; this catches a rotation.
//   node tools/witness/p2a-receipts.mjs <data-root>/logs > receipts.txt
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

const dir = process.argv[2];
const WANT = /^(message: history read|message: history read again in full|message: missing history range filled|message: history snapshot ready|message: next-request estimate.*|conversation transcript index read|conversation transcript read summary|conversation transcript lock slow|message: context compaction ended|message: context summary chunk completed|message: context checkpoint projected|conversation\.branch\..*|conversation send attachment selected)$/;
const SKIP = new Set(['time', 'level', 'msg', 'module', 'source']);
const files = fs.readdirSync(dir).filter((f) => f.startsWith('gormlin.log.jsonl')).sort((a, b) => (a === 'gormlin.log.jsonl') - (b === 'gormlin.log.jsonl') || a.localeCompare(b));
for (const f of files) {
  const raw = fs.readFileSync(path.join(dir, f));
  const text = f.endsWith('.gz') ? zlib.gunzipSync(raw).toString('utf8') : raw.toString('utf8');
  let n = 0;
  for (const line of text.split('\n')) {
    if (!line) continue;
    let r;
    try { r = JSON.parse(line); } catch { continue; }
    if (!WANT.test(r.msg || '')) continue;
    n++;
    const rest = Object.entries(r).filter(([k]) => !SKIP.has(k)).map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' ');
    console.log(`${r.time} ${r.level} ${JSON.stringify(r.msg)} ${rest}`);
  }
  console.error(`${f}: ${n} receipts`);
}
