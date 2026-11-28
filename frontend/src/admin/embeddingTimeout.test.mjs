import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const palaceConstants = await moduleURL('../bridge/palaceConstants.ts');
const { EMBEDDING_TIMEOUT_DETAIL, embeddingTimeoutProblem } = await import(await moduleURL('./embeddingTimeout.ts', { '../bridge/palaceConstants': palaceConstants }));

// 1 through seam.MaxPalaceEmbeddingTimeoutSeconds are the whole seconds a
// time.Duration holds. Both host doors refuse anything else (internal/config
// validation.go, internal/palace/embedding_config_validate.go); Admin refuses
// the same set before asking, and names the bound when it does.
test('whole seconds from 1 through the representable ceiling are accepted', () => {
  for (const value of ['1', '2', '600', '9223372036']) assert.equal(embeddingTimeoutProblem(value), null, value);
});

test('zero, fractions, empty and past the ceiling are refused with the range', () => {
  for (const value of ['', '  ', '0', '-1', '1.5', '9223372037', 'abc', '1e19']) {
    const problem = embeddingTimeoutProblem(value);
    assert.ok(problem, `${JSON.stringify(value)} should be refused`);
    assert.match(problem, /from 1 to 9,223,372,036/);
  }
});

test('the guidance names the range as a representation limit, not a chosen cap', () => {
  assert.match(EMBEDDING_TIMEOUT_DETAIL, /only time limit/);
  assert.match(EMBEDDING_TIMEOUT_DETAIL, /from 1 to 9,223,372,036 inclusive/);
  assert.match(EMBEDDING_TIMEOUT_DETAIL, /64-bit duration/);
  assert.match(EMBEDDING_TIMEOUT_DETAIL, /not a cap Gormlin chose/);
  assert.match(EMBEDDING_TIMEOUT_DETAIL, /Stop or cancel still ends the work sooner/);
});
