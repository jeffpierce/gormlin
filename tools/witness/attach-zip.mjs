// attach-zip: the real Attach file button with a ZIP built here, holding a nested page with a text marker and a
// binary entry. The host must take the archive (no extension allowlist), and what the provider is sent must carry
// text from inside it, not only the chip's Ready word and not only the archive's name (gormlin_bugs:819). The marker
// is typed nowhere, so a request that holds it carried the archive's own bytes to the model; mock-model.mjs looks for
// it (ZIP_MARKER there) and quotes the text around it. The turn must then complete and be saved.
import fs from 'node:fs';
import path from 'node:path';
import { committedTurnOf, logClockMs, sentTo } from './lib.mjs';
import { report, sendPrompt, untilTrue } from './scenarios.mjs';

const MARKER = 'WITNESS_ZIP_MARKER'; // written inside nested/index.html below and typed nowhere
const PAGE = `<!doctype html>\n<title>witness nested page</title>\n<h1>witness nested page</h1>\n<p>${MARKER}</p>\n`;
const NOTES = 'witness nested notes: one line of plain text\n';
const BINARY = Buffer.from([0x00, 0x01, 0x02, 0x03, 0xff, 0xfe, 0x7f, 0x80, 0x1a, 0x0d, 0x00, 0xc3, 0x28, 0x00, 0xde, 0xad, 0x00, 0x00]);

// A ZIP of stored (uncompressed) entries: no library, and every entry's bytes are exactly the ones written below.
const crcTable = (() => {
  const table = new Uint32Array(256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[i] = c >>> 0;
  }
  return table;
})();
const crc32 = (buf) => { let c = 0xffffffff; for (const b of buf) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };

export function zip(entries) {
  const local = [], central = [];
  let offset = 0;
  for (const { name, data } of entries) {
    const nameBytes = Buffer.from(name, 'utf8');
    const crc = crc32(data);
    const head = Buffer.alloc(30);
    head.writeUInt32LE(0x04034b50, 0); head.writeUInt16LE(20, 4); head.writeUInt16LE(0, 6); head.writeUInt16LE(0, 8); // signature, version, flags, stored
    head.writeUInt16LE(0, 10); head.writeUInt16LE(0x21, 12); // 1980-01-01, a fixed time so the archive is the same everywhere
    head.writeUInt32LE(crc, 14); head.writeUInt32LE(data.length, 18); head.writeUInt32LE(data.length, 22);
    head.writeUInt16LE(nameBytes.length, 26); head.writeUInt16LE(0, 28);
    local.push(head, nameBytes, data);
    const dir = Buffer.alloc(46);
    dir.writeUInt32LE(0x02014b50, 0); dir.writeUInt16LE(20, 4); dir.writeUInt16LE(20, 6); dir.writeUInt16LE(0, 8);
    dir.writeUInt16LE(0, 10); dir.writeUInt16LE(0, 12); dir.writeUInt16LE(0x21, 14);
    dir.writeUInt32LE(crc, 16); dir.writeUInt32LE(data.length, 20); dir.writeUInt32LE(data.length, 24);
    dir.writeUInt16LE(nameBytes.length, 28); dir.writeUInt16LE(0, 30); dir.writeUInt16LE(0, 32); dir.writeUInt16LE(0, 34);
    dir.writeUInt16LE(0, 36); dir.writeUInt32LE(0, 38); dir.writeUInt32LE(offset, 42);
    central.push(dir, nameBytes);
    offset += 30 + nameBytes.length + data.length;
  }
  const directory = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0); end.writeUInt16LE(0, 4); end.writeUInt16LE(0, 6);
  end.writeUInt16LE(entries.length, 8); end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(directory.length, 12); end.writeUInt32LE(offset, 16); end.writeUInt16LE(0, 20);
  return Buffer.concat([...local, directory, end]);
}

const mockRows = (ctx) => {
  try {
    return fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean).map((l) => { try { return JSON.parse(l); } catch { return {}; } });
  } catch { return []; }
};

export async function attachZip(ctx) {
  const { page } = ctx;
  const typed = 'witness zipattach: say in one line what the archive holds.'; // the marker is deliberately absent
  const archive = path.join(path.dirname(ctx.mockLog), 'witness-nested.zip');
  const entries = [
    { name: 'nested/index.html', data: Buffer.from(PAGE, 'utf8') }, // the name has no marker: only its contents do
    { name: 'nested/pixel.bin', data: BINARY },
    { name: 'nested/notes.txt', data: Buffer.from(NOTES, 'utf8') },
  ];
  fs.writeFileSync(archive, zip(entries));
  const t0 = ctx.log.mark();
  const chooser = page.waitForEvent('filechooser', { timeout: 20000 });
  await page.getByRole('button', { name: /^Attach file/ }).first().click();
  await (await chooser).setFiles(archive);
  // 'attachment import' is the host's receipt for the upload itself; a refused one names its reason.
  let imported = null;
  await untilTrue(() => (imported = ctx.log.after(t0).find((r) => r.msg === 'attachment import' && r.outcome === 'ready') || null) !== null,
    90000, 'the archive import finished').catch(() => {});
  const refused = ctx.log.after(t0).find((r) => r.msg === 'attachment import' && r.outcome === 'refused');
  const chip = page.getByRole('group', { name: /witness-nested\.zip/ }).first();
  const chipLabel = await chip.waitFor({ state: 'visible', timeout: imported ? 15000 : 1000 })
    .then(() => chip.getAttribute('aria-label'), () => 'not shown');
  await ctx.shot('zip-attached');
  await sendPrompt(ctx, typed).catch((e) => console.log(`attach-zip: send failed: ${e.message}`));
  // The request that carries this send: the one whose prompt is this send, and the one holding the archive's text
  // (a route that retries the turn may carry it in a later request).
  const newest = (test) => mockRows(ctx).filter((r) => r.kind === 'chat' && test(r)).pop() || null;
  let row = null, marker = null;
  await untilTrue(() => {
    marker = newest((r) => r.has_zip_marker);
    row = marker || newest((r) => /zipattach/.test(r.prompt || ''));
    return Boolean(row);
  }, 60000, 'the send reached the model').catch(() => {});
  if (row && !marker) await untilTrue(() => Boolean(marker = newest((r) => r.has_zip_marker)), 15000, 'a later request carrying the archive\'s text').catch(() => {});
  const done = await untilTrue(() => { const after = ctx.log.after(t0); return after.some(committedTurnOf(sentTo(after))); },
    90000, 'the send\'s turn completed and was saved').then(() => true, () => false);
  // What the host made of the file on its way to the provider (form is the adapter path it chose).
  const materialized = ctx.log.after(t0).filter((r) => r.msg === 'attachment materialized');
  await ctx.shot('zip-sent');
  report(ctx, 'attach-zip', t0, {
    archive: `${entries.length} entries, ${fs.statSync(archive).size} bytes (nested page with the marker, a binary entry, plain text)`,
    import: imported ? `${imported.outcome} kind=${imported.kind} media_type=${imported.media_type} bytes=${imported.bytes} digest=${imported.digest} (${logClockMs(t0, imported)} ms, log clock)`
      : refused ? `REFUSED ${refused.error_code}: ${refused.reason}` : 'no attachment import receipt within 90 s',
    composer_chip: chipLabel,
    materialized: materialized.length ? materialized.map((r) => `form=${r.form} media_type=${r.media_type} bytes=${r.bytes}`).join(' | ') : 'no attachment materialized line',
    typed_text_has_marker: typed.includes(MARKER),
    request: row ? `messages=${row.messages} shapes=${(row.shapes || []).join(' ')}` : 'no request after the send within 60 s',
    request_has_marker: marker ? `yes, around: ${marker.zip_marker_excerpt}` : row ? `NO (its prompt: ${String(row.prompt || '').slice(0, 140)})` : 'n/a',
    request_entry_names: row ? (row.zip_names ? 'yes (the archive\'s entry names are in the request)' : 'no (not even the entry names)') : 'n/a',
    turn: done ? 'completed and saved' : 'no completed message.turn within 90 s',
  }, {
    'the archive was taken as a document': Boolean(imported) && imported.kind === 'document',
    'the model\'s request held text from inside the archive, not only its name': Boolean(marker) && !typed.includes(MARKER),
    'the send completed': done,
  });
}
