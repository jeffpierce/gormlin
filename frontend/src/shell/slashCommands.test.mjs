import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const catalogPath = '../../../contracts/catalog/slash-commands.v1.json';
const catalogText = await readFile(new URL(catalogPath, import.meta.url), 'utf8');
const jsonModule = `data:text/javascript;base64,${Buffer.from(`export default ${catalogText};`).toString('base64')}`;
const source = await readFile(new URL('./slashCommands.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText.replaceAll(`'${catalogPath}'`, `'${jsonModule}'`);
const { SLASH_COMMANDS, slashRows, slashPrefix, slashInsertText } = await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);

test('the menu lists exactly the commands in the shared catalog, including every host command', () => {
  const all = slashRows('/', true).map((row) => row.text);
  assert.deepEqual(all, JSON.parse(catalogText).commands.map((command) => command.text));
  assert.ok(SLASH_COMMANDS.some((command) => command.handler === 'host'));
});

test('short list is at most five common commands plus the All row; typing filters by prefix', () => {
  const short = slashRows('/', false);
  assert.equal(short.at(-1), 'all');
  assert.ok(short.length <= 6 && short.slice(0, -1).every((row) => row.common));
  assert.deepEqual(slashRows('/comp', true).map((row) => row.text).every((text) => text.startsWith('/comp')), true);
  assert.deepEqual(slashRows('/zzz', false), []);
});

test('only a slash at position 0 with no whitespace opens the menu', () => {
  assert.equal(slashPrefix('/co'), '/co');
  for (const draft of ['', 'a/', ' /', '/compact summarize', '/a\nb']) assert.equal(slashPrefix(draft), null);
});

test('/d offers /deep as its first row, and choosing it yields "/deep " (witness 2026-11-04: it showed only an All row)', () => {
  const [first] = slashRows('/d', false);
  assert.equal(first.text, '/deep');
  assert.equal(slashInsertText(first), '/deep ');
  assert.equal(slashInsertText(slashRows('/q', false)[0]), '/quick ');
  assert.equal(slashInsertText(slashRows('/ne', false)[0]), '/new');
});
