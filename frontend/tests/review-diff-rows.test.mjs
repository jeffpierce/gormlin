import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/reviewDiffRender.tsx', import.meta.url)), formats: ['es'], fileName: 'review-diff-render' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderReviewDiffFile, REVIEW_DIFF_FIRST_ROWS } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const unescape = (text) => text.replace(/<[^>]+>/g, '').replace(/&quot;/g, '"').replace(/&#x27;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
const ROW = /<div class="reviewDiff__row reviewDiff__row--([a-z]+)"><span class="reviewDiff__lead"(?: data-gormlin-diff="([a-z]+)")?>(.*?)<\/span><span class="reviewDiff__text">(.*?)<\/span><\/div>/g;
const CELL = (name) => new RegExp(`<span class="reviewDiff__${name}"[^>]*>(.*?)</span>`);
function rows(html) {
  return [...html.matchAll(ROW)].map(([, kind, systemDiff, lead, text]) => ({ kind, systemDiff, text: unescape(text),
    oldNumber: CELL('number reviewDiff__number--old').exec(lead)[1], newNumber: CELL('number reviewDiff__number--new').exec(lead)[1],
    sign: CELL('sign').exec(lead)[1], signHidden: /<span class="reviewDiff__sign" aria-hidden="true">/.test(lead),
    label: unescape(/<span class="sr-only">(.*?)<\/span>/.exec(lead)[1]) }));
}
// The label a reader hears before each kind of line; it carries the line number the gutter may hide.
const expectedLabel = (line) => line.kind === 'added' ? `Added${line.text === '' ? ' blank' : ''} line ${line.new_line}: `
  : line.kind === 'removed' ? `Removed${line.text === '' ? ' blank' : ''} line ${line.old_line}: `
    : line.kind === 'context' ? `Unchanged${line.text === '' ? ' blank' : ''} line ${line.new_line}: ` : line.kind === 'note' ? 'Note: ' : undefined;

test('every retained line becomes one row of its own kind, marked by glyph and label as well as colour', () => {
  for (const index of [0, 1]) {
    const { html, path, lines } = renderReviewDiffFile(index);
    const painted = rows(html);
    assert.deepEqual(painted.map((row) => row.kind), lines.map((line) => line.kind), path);
    assert.match(html, new RegExp(`<div class="reviewDiff" role="group" tabindex="0" aria-label="Lines of ${path.replace(/[./]/g, '\\$&')}">`));
    painted.forEach((row, at) => {
      const line = lines[at];
      assert.equal(row.signHidden, true, `${path} row ${at}: the glyph is not read twice`);
      assert.equal(row.sign, line.kind === 'added' ? '+' : line.kind === 'removed' ? '-' : ' ', `${path} row ${at} glyph`);
      assert.equal(row.systemDiff, line.kind === 'added' || line.kind === 'removed' ? line.kind : undefined, `${path} row ${at} forced-colours edge`);
      assert.equal(row.oldNumber, line.old_line === undefined ? '' : String(line.old_line), `${path} row ${at} old gutter`);
      assert.equal(row.newNumber, line.new_line === undefined ? '' : String(line.new_line), `${path} row ${at} new gutter`);
      if (line.kind === 'hunk') assert.equal(row.text, line.text, `${path} row ${at}: the hunk header stays visible`);
      else { assert.equal(row.label, expectedLabel(line), `${path} row ${at} label`); assert.equal(row.text, line.text, `${path} row ${at} text`); }
    });
  }
  const edit = rows(renderReviewDiffFile(0).html);
  assert.equal(edit[0].label, 'Section: before lines 9 to 22, after lines 9 to 25: ');
  const added = rows(renderReviewDiffFile(1).html);
  assert.equal(added[0].label, 'Section: before nothing, after lines 1 to 26: ');
  assert.equal(added.at(-1).kind, 'note');
  assert.equal(added.at(-1).text, 'No newline at end of file');
});

test('a long file paints its first rows and says how many remain; a very long line is kept whole', () => {
  const { html, lines } = renderReviewDiffFile(2);
  const painted = rows(html);
  assert.ok(lines.length > REVIEW_DIFF_FIRST_ROWS, 'the fixture file is longer than the first window');
  assert.equal(painted.length, REVIEW_DIFF_FIRST_ROWS);
  assert.match(html, new RegExp(`<button type="button" class="reviewFile__more">Show the remaining ${lines.length - REVIEW_DIFF_FIRST_ROWS} lines</button>`));
  const longest = lines.reduce((best, line) => line.text.length > best.text.length ? line : best);
  assert.ok(longest.text.length > 300);
  assert.ok(painted.some((row) => row.kind === longest.kind && row.text === longest.text), 'the long line is one unwrapped row');
});
