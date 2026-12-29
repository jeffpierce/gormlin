// Scratch branch only. Who holds the page's memory: reads a heap snapshot of any size and writes what each thing retains.
import fs from 'node:fs';

function parse(file) {
  const fd = fs.openSync(file, 'r'); const size = fs.fstatSync(fd).size;
  const buf = Buffer.alloc(1 << 26); let at = 0, len = 0, base = 0;
  const fill = () => { base += len; len = fs.readSync(fd, buf, 0, buf.length, base); at = 0; return len > 0; };
  const byte = () => { if (at >= len && !fill()) return -1; return buf[at++]; };
  const until = (word) => { let k = 0; for (;;) { const b = byte(); if (b < 0) return false; if (b === word.charCodeAt(k)) { k++; if (k === word.length) return true; } else k = b === word.charCodeAt(0) ? 1 : 0; } };
  // the header holds the field names and the counts
  const head = Buffer.alloc(1 << 16); fs.readSync(fd, head, 0, head.length, 0);
  const text = head.toString('utf8'); const start = text.indexOf('"snapshot":') + 11;
  let depth = 0, end = start; for (; end < text.length; end++) { if (text[end] === '{') depth++; if (text[end] === '}') { depth--; if (!depth) break; } }
  const meta = JSON.parse(text.slice(start, end + 1));
  const NF = meta.meta.node_fields, EF = meta.meta.edge_fields.length;
  const numbers = (count) => { const a = new Uint32Array(count); let i = 0, v = 0, any = false; for (;;) { const b = byte(); if (b >= 48 && b <= 57) { v = v * 10 + b - 48; any = true; } else { if (any) { a[i++] = v; v = 0; any = false; } if (b === 93 || b < 0) return a; } } };
  until('"nodes":['); const nodes = numbers(meta.node_count * NF.length);
  until('"edges":['); const edges = numbers(meta.edge_count * EF);
  until('"strings":[');
  const strings = []; let part = [], inside = false, esc = false;
  for (;;) {
    const b = byte(); if (b < 0) break;
    if (!inside) { if (b === 34) { inside = true; part = []; } else if (b === 93) break; continue; }
    if (esc) { esc = false; if (part.length < 200) part.push(92, b); continue; }
    if (b === 92) { esc = true; continue; }
    if (b === 34) { inside = false; let s = Buffer.from(part).toString('utf8'); try { s = JSON.parse(`"${s}"`); } catch { /* cut */ } strings.push(s); continue; }
    if (part.length < 200) part.push(b);
  }
  fs.closeSync(fd);
  return { meta, nodes, edges, strings, NF, EF, size };
}

export function analyse(file, report) {
  const { meta, nodes, edges, strings, NF, EF } = parse(file);
  const S = NF.length, N = meta.node_count, E = meta.edge_count;
  const T = NF.indexOf('type'), NAME = NF.indexOf('name'), SELF = NF.indexOf('self_size'), COUNT = NF.indexOf('edge_count'), DET = NF.indexOf('detachedness');
  const types = meta.meta.node_types[0], etypes = meta.meta.edge_types[0];
  const weak = etypes.indexOf('weak'), element = etypes.indexOf('element'), hidden = etypes.indexOf('hidden');
  const first = new Uint32Array(N + 1); for (let i = 0; i < N; i++) first[i + 1] = first[i] + nodes[i * S + COUNT];
  const to = new Uint32Array(E); for (let e = 0; e < E; e++) to[e] = nodes.length ? edges[e * EF + 2] / S : 0;
  // depth first order from the root, over strong edges
  const order = new Int32Array(N).fill(-1), post = []; const stack = [0], next = first.slice(0, N); order[0] = 0;
  while (stack.length) { const v = stack[stack.length - 1]; let pushed = false; while (next[v] < first[v + 1]) { const e = next[v]++; if (edges[e * EF] === weak) continue; const w = to[e]; if (order[w] === -1) { order[w] = 0; stack.push(w); pushed = true; break; } } if (!pushed) { stack.pop(); order[v] = post.length; post.push(v); } }
  // predecessors
  const pc = new Uint32Array(N + 1); for (let v = 0; v < N; v++) if (order[v] >= 0) for (let e = first[v]; e < first[v + 1]; e++) if (edges[e * EF] !== weak) pc[to[e] + 1]++;
  for (let i = 0; i < N; i++) pc[i + 1] += pc[i]; const fillAt = pc.slice(0, N), pred = new Uint32Array(pc[N]), via = new Uint32Array(pc[N]);
  for (let v = 0; v < N; v++) if (order[v] >= 0) for (let e = first[v]; e < first[v + 1]; e++) if (edges[e * EF] !== weak) { const w = to[e]; pred[fillAt[w]] = v; via[fillAt[w]++] = e; }
  const dom = new Int32Array(N).fill(-1); dom[0] = 0; let changed = true, rounds = 0;
  while (changed && rounds++ < 60) { changed = false; for (let i = post.length - 1; i >= 0; i--) { const v = post[i]; if (v === 0) continue; let d = -1; for (let p = pc[v]; p < pc[v + 1]; p++) { let u = pred[p]; if (dom[u] < 0) continue; if (d < 0) { d = u; continue; } let a = u, b = d; while (a !== b) { while (order[a] < order[b]) a = dom[a]; while (order[b] < order[a]) b = dom[b]; } d = a; } if (d !== dom[v]) { dom[v] = d; changed = true; } } }
  const kept = new Float64Array(N); for (let i = 0; i < N; i++) kept[i] = nodes[i * S + SELF];
  for (const v of post) if (v !== 0 && dom[v] >= 0) kept[dom[v]] += kept[v];
  const out = []; const say = (s) => out.push(s); const mb = (x) => (x / 1048576).toFixed(1);
  const name = (v) => `${types[nodes[v * S + T]]}:${String(strings[nodes[v * S + NAME]]).slice(0, 70).replace(/\s+/g, ' ')}`;
  const label = (e) => { const t = edges[e * EF], k = edges[e * EF + 1]; return t === element || t === hidden ? `[${k}]` : String(strings[k]).slice(0, 60); };
  // the edge from the dominator when there is one, else the first strong edge in
  const edgeIn = (v) => { for (let p = pc[v]; p < pc[v + 1]; p++) if (pred[p] === dom[v]) return via[p]; return pc[v] < pc[v + 1] ? via[pc[v]] : -1; };
  const trail = (v, steps = 9) => { const s = []; for (let i = 0; i < steps && v > 0; i++) { const e = edgeIn(v); s.push(`${e < 0 ? '?' : label(e)} of ${name(dom[v])}`); v = dom[v]; } return s.join(' < '); };
  say(`nodes ${N}, edges ${E}, total ${mb(kept[0])} MB, rounds ${rounds}`);
  const byType = {}; for (let v = 0; v < N; v++) { const t = types[nodes[v * S + T]]; byType[t] = (byType[t] ?? 0) + nodes[v * S + SELF]; }
  say('self by type: ' + Object.entries(byType).sort((a, b) => b[1] - a[1]).map(([k, x]) => `${k} ${mb(x)}`).join(', '));
  const group = (title, key, value, top = 45) => { const m = new Map(); for (let v = 1; v < N; v++) { if (order[v] < 0) continue; const k = key(v); if (k === null) continue; const r = m.get(k) ?? [0, 0]; r[0] += value(v); r[1]++; m.set(k, r); } say(`\n--- ${title}`); for (const [k, r] of [...m].sort((a, b) => b[1][0] - a[1][0]).slice(0, top)) say(`${mb(r[0]).padStart(8)} MB ${String(r[1]).padStart(8)} x ${k}`); };
  const self = (v) => nodes[v * S + SELF];
  const isString = (v) => /string/.test(types[nodes[v * S + T]]);
  group('strings, by the field that holds them', (v) => { if (!isString(v)) return null; let e = edgeIn(v), u = dom[v], hop = 0; while (u > 0 && isString(u) && hop++ < 20) { e = edgeIn(u); u = dom[u]; } return e < 0 ? '?' : `${label(e).replace(/\d+/g, '#')} of ${name(u).replace(/\d+/g, '#')}`; }, self);
  group('self size, by kind and name', (v) => isString(v) ? null : name(v).replace(/\d+/g, '#'), self);
  if (DET >= 0) { let c = 0, b = 0; const m = new Map(); for (let v = 0; v < N; v++) if (nodes[v * S + DET] === 2) { c++; b += self(v); const k = name(v); m.set(k, (m.get(k) ?? 0) + 1); } say(`\ndetached DOM: ${c} nodes, ${mb(b)} MB self: ${[...m].sort((a, b) => b[1] - a[1]).slice(0, 12).map(([k, x]) => `${k} ${x}`).join(', ')}`);
    let shown = 0; for (let v = 0; v < N && shown < 12; v++) if (nodes[v * S + DET] === 2 && nodes[dom[v] * S + DET] !== 2 && kept[v] > 20000) { shown++; say(`  detached ${name(v)} keeps ${mb(kept[v])} MB: ${trail(v, 12)}`); } }
  // the largest holders: a node whose dominator holds much more than it, or that is itself big
  say('\n--- largest holders');
  const big = []; for (let v = 1; v < N; v++) if (order[v] >= 0 && kept[v] > 1048576) big.push(v);
  big.sort((a, b) => kept[b] - kept[a]);
  const listed = new Set(); let printed = 0;
  for (const v of big) { if (printed >= 70) break; let child = 0; for (let e = first[v]; e < first[v + 1]; e++) if (dom[to[e]] === v && kept[to[e]] > child) child = kept[to[e]]; if (child > kept[v] * 0.85) continue; listed.add(v); printed++; say(`${mb(kept[v]).padStart(8)} MB ${name(v)}: ${trail(v)}`); }
  // every kept list of chat rows: how many, and the shortest way from the roots to some of them, with the functions that hold it
  const holders = new Map();
  for (let v = 0; v < N; v++) if (order[v] >= 0 && types[nodes[v * S + T]] === 'closure') for (let e = first[v]; e < first[v + 1]; e++) if (label(e) === 'context') { const c = to[e]; const l = holders.get(c) ?? []; if (l.length < 5) l.push(String(strings[nodes[v * S + NAME]]).slice(0, 50) || 'anonymous'); holders.set(c, l); }
  const from = new Int32Array(N).fill(-1); const queue = new Int32Array(N); let qh = 0, qt = 0; queue[qt++] = 0; from[0] = -2;
  while (qh < qt) { const v = queue[qh++]; for (let e = first[v]; e < first[v + 1]; e++) { if (edges[e * EF] === weak) continue; const w = to[e]; if (from[w] === -1) { from[w] = e; queue[qt++] = w; } } }
  const owner = new Int32Array(E); for (let v = 0; v < N; v++) for (let e = first[v]; e < first[v + 1]; e++) owner[e] = v;
  const shortest = (v) => { const s = []; while (v > 0 && from[v] >= 0 && s.length < 60) { const u = owner[from[v]]; s.push(`${label(from[v])} of ${name(u)}${holders.has(u) ? ` {${holders.get(u).join(', ')}}` : ''}`); v = u; } return s; };
  const lists = new Map();
  for (let v = 0; v < N; v++) if (order[v] >= 0) for (let e = first[v]; e < first[v + 1]; e++) if (label(e) === 'messages' && /Array/.test(name(to[e]))) { let len = 0; const w = to[e]; for (let f = first[w]; f < first[w + 1]; f++) if (edges[f * EF] === element) len++; if (len > 30) lists.set(w, len); }
  say(`\n--- whole chats held (arrays under "messages" with more than 30 rows): ${lists.size}`);
  const sorted = [...lists].sort((a, b) => kept[b[0]] - kept[a[0]]);
  for (const [v, len] of sorted.filter((_, i) => i < 3 || i % Math.max(1, Math.floor(sorted.length / 5)) === 0).slice(0, 8)) { say(`\n${len} rows, keeps ${mb(kept[v])} MB`); for (const s of shortest(v)) say(`   ${s}`); }
  const hops = new Map(); for (const [v] of lists) { const seen = new Set(shortest(v).map((s) => s.replace(/@\d+/g, '@').slice(0, 200))); for (const s of seen) hops.set(s, (hops.get(s) ?? 0) + 1); }
  say('\nsteps most of these ways go through:'); for (const [s, c] of [...hops].sort((a, b) => b[1] - a[1]).slice(0, 40)) say(`${String(c).padStart(5)} ${s}`);
  fs.writeFileSync(report, out.join('\n') + '\n');
  console.log(out.slice(0, 2).join('\n'));
  const cut = (title, n) => { const i = out.findIndex((l) => l.includes(title)); if (i >= 0) console.log(out.slice(i, i + n).map((l) => l.slice(0, 330)).join('\n')); };
  cut('strings, by the field', 22); cut('self size, by kind', 26); cut('detached DOM', 10); cut('largest holders', 14); cut('whole chats held', 3); cut('steps most of', 40);
}
if (process.argv[2] && process.argv[1].endsWith('heap.mjs')) analyse(process.argv[2], process.argv[3]);
