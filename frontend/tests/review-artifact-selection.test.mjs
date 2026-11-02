import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import ts from 'typescript';

async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const wireURL = await moduleURL('../src/bridge/reviewProposal.ts');
const { resolveReviewRequestedFile, reviewFileKey } = await import(await moduleURL('../src/review/reviewManifest.ts', { '../bridge/reviewProposal': wireURL }));

// Source100's real failure shape: catalog location is present; the historical
// worker Review projection intentionally has repository/files, without locations.
const file = { path: 'src/shared.txt', disposition: 'modified', before_sha256: 'before', after_sha256: 'after',
  before_mode: '100644', after_mode: '100644', binary: false, added: 1, removed: 1 };
const worker = { proposal_id: '92c260091ac325cbc02ddc29b2e7b3bf', run_id: '77fddc0aab00843c99396540d85d7df3',
  task_id: 'worker-task', attempt_id: 'worker-attempt', standing_agent_id: 'worker', repository: '/legacy-repository',
  base_commit: 'base', files: [file], revision: 1, digest: 'retained-change', state: 'proposed' };
const target = { path: file.path, location_id: 'catalog-repository-location', digest: worker.digest, revision: worker.revision };

test('a catalog-qualified legacy Diff resolves the actual unqualified Review member for validation and focus', () => {
  const before = JSON.stringify({ worker, target });
  const selected = resolveReviewRequestedFile(worker, target);
  assert.equal(selected.path, file.path);
  assert.equal(selected.repository, worker.repository);
  assert.equal(selected.location_id, undefined);
  assert.equal(reviewFileKey(selected), file.path); // Same key used by the existing Review file/focus map.
  assert.equal(JSON.stringify({ worker, target }), before); // Historical proposal and receipt target remain unchanged.
  assert.equal(resolveReviewRequestedFile(worker, { ...target, path: 'not-retained.txt' }), undefined);
  assert.equal(resolveReviewRequestedFile(worker, { ...target, digest: 'another-change' }), undefined);
  assert.equal(resolveReviewRequestedFile(worker, { ...target, revision: 2 }), undefined);
  assert.equal(resolveReviewRequestedFile(worker, { ...target, digest: undefined }), undefined);
  assert.equal(resolveReviewRequestedFile(worker, { ...target, revision: undefined }), undefined);
  assert.equal(resolveReviewRequestedFile(worker, { path: file.path }).path, file.path);
  assert.equal(resolveReviewRequestedFile({ ...worker, revision: 2 }, target).path, file.path); // Same immutable content, later state revision.
});

test('aggregate equal paths retain exact repository location and cannot use legacy selection semantics', () => {
  const { task_id, attempt_id, standing_agent_id, repository, base_commit, files, ...common } = worker;
  const aggregate = { ...common, origin: { kind: 'run_review_set' }, repository_captures: ['left', 'right'].map((location_id) => ({ location_id,
    repository: `/${location_id}`, base_commit: 'base', digest: `${location_id}-digest`, files: [file] })) };
  const left = resolveReviewRequestedFile(aggregate, { ...target, location_id: 'left' });
  const right = resolveReviewRequestedFile(aggregate, { ...target, location_id: 'right' });
  assert.equal(left.repository, '/left'); assert.equal(right.repository, '/right');
  assert.notEqual(reviewFileKey(left), reviewFileKey(right));
  assert.equal(resolveReviewRequestedFile(aggregate, target), undefined);
  assert.equal(resolveReviewRequestedFile(aggregate, { ...target, location_id: undefined }), undefined);
  assert.equal(resolveReviewRequestedFile(aggregate, { ...target, location_id: 'left', digest: 'stale' }), undefined);
});
