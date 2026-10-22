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
const artifactParserURL = await moduleURL('./runArtifactsParsers.ts');
const { parseRunArtifactsReply, parseRunArtifactsOpenReceipt } = await import(artifactParserURL);
const proposalParserURL = await moduleURL('./reviewProposalParser.ts', { './runArtifactsParsers': artifactParserURL });
const { parseReviewProposal } = await import(proposalParserURL);
const reviewWireURL = await moduleURL('./reviewWire.ts');
const { reviewManifest, reviewFileKey, canApproveReview, canRevertReview } = await import(await moduleURL('../review/reviewManifest.ts', { '../bridge/reviewWire': reviewWireURL }));
const { readRunArtifactsSnapshot, ARTIFACT_READ_SUPERSEDED } = await import(await moduleURL('../control-plane/readRunArtifactsSnapshot.ts'));
const { projectRunArtifacts } = await import(await moduleURL('../control-plane/runArtifactPresentation.ts'));
const repositoryResultsURL = await moduleURL('./reviewRepositoryResults.ts');
const { parseReviewRepositoryResults } = await import(repositoryResultsURL);
const { encodeEntry, decodeEntry, sameCommand } = await import(await moduleURL('../review/reviewJournalCodec.ts', { '../bridge/reviewRepositoryResults': repositoryResultsURL }));
const { reviewRequests } = await import(await moduleURL('./reviewRequests.ts', { './schemaNames': await moduleURL('./schemaNames.ts'), './reviewProposalParser': proposalParserURL, './reviewRepositoryResults': repositoryResultsURL, './reviewWire': reviewWireURL }));

const source = { source_id: 'source-1', source_kind: 'review_proposal', publication_id: 'publication-1' };
const file = (id, location = 'repository-1') => ({ artifact_id: id, group: 'uncommitted', kind: 'code', location_id: location, repository: '/repo', path: 'same.txt', state: 'uncommitted', sources: [source] });
const page = (overrides = {}) => ({ run_id: 'run', snapshot_id: 'snapshot', catalog_revision: 4, observed_at: '2026-10-18T16:00:00Z',
  file_count: 2, uncommitted_count: 2, source_set_id: 'set', source_set_digest: 'set-digest', files: [], resources: [], issues: [], open_receipts: [], has_more: false, ...overrides });
const manifestFile = { path: 'same.txt', disposition: 'added', before_sha256: '', after_sha256: 'after', before_mode: '', after_mode: '100644', binary: false, added: 1, removed: 0, sources: [{ ...source, digest: 'source-digest' }] };
const setRef = { run_id: 'run', snapshot_id: 'snapshot', source_set_id: 'set', catalog_revision: 4, digest: 'set-digest' };
const proposal = { proposal_id: 'proposal', run_id: 'run', intent: 'Review this job', state: 'proposed', revision: 1, created_at: '2026-10-18T16:00:00Z', digest: 'aggregate-digest',
  origin: { kind: 'run_review_set', run_review_set: { operator: { endpoint_id: 'endpoint', endpoint_generation: 1, principal_id: 'operator', host_id: 'host' },
    parent: { conversation_id: 'parent', standing_agent_id: 'prime', head_id: 'head', generation: 0 }, source_set: setRef, captured_at: '2026-10-18T16:00:00Z' } },
  repository_captures: ['left', 'right'].map((location) => ({ location_id: location, repository: `/${location}`, base_commit: 'base', digest: `${location}-digest`, files: [manifestFile] })) };

test('inventory retains measured zero, unknown counts and the exact host action source', () => {
  const zero = parseRunArtifactsReply(page({ file_count: 0, uncommitted_count: 0 }), { run_id: 'run' });
  assert.equal(zero.file_count, 0);
  assert.equal(zero.uncommitted_count, 0);
  const unknown = parseRunArtifactsReply(page({ file_count: null, uncommitted_count: undefined }), { run_id: 'run' });
  assert.equal(unknown.file_count, undefined);
  assert.equal(unknown.uncommitted_count, undefined);
  const row = { ...file('file'), state: 'committed', short_commit: 'abcdef1', version_id: 'retained-version', sources: [source, { ...source, source_id: 'source-2' }], action: { kind: 'open', source_id: 'source-2', version_id: 'retained-version' } };
  const parsed = parseRunArtifactsReply(page({ files: [row] }), { run_id: 'run' });
  assert.equal(parsed.files[0].action.source_id, 'source-2');
  assert.equal(parsed.files[0].version_id, 'retained-version');
  assert.equal(parsed.files[0].agent_name, undefined);
  assert.throws(() => parseRunArtifactsReply(page({ files: [{ ...row, state: 'command_exit', exit_code: undefined }] }), { run_id: 'run' }));
  assert.throws(() => parseRunArtifactsReply(page(), { run_id: 'another-run' }));
  assert.throws(() => parseRunArtifactsReply(page({ open_receipts: [{ command_id: 'open', run_id: 'another-run', artifact_id: 'file', source_id: 'source-1', effect: 'editor_launched', state: 'launched' }] }), { run_id: 'run' }));
});

test('all file pages settle together under one snapshot and repeated immutable resource metadata', async () => {
  const calls = [], resource = { resource_id: 'resource', kind: 'command', label: 'Retained command output', sources: [source] };
  let release;
  const gate = new Promise((resolve) => { release = resolve; });
  let settled = false;
  const result = readRunArtifactsSnapshot({ queryRunArtifacts: async (query) => {
    calls.push(query);
    if (!query.cursor) return page({ files: [file('left', 'left')], resources: [resource], has_more: true, next_cursor: '1' });
    await gate;
    return page({ files: [file('right', 'right')], resources: [resource] });
  } }, 'run', () => true).then((value) => { settled = true; return value; });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(settled, false);
  assert.deepEqual(calls[1], { run_id: 'run', snapshot_id: 'snapshot', cursor: '1' });
  release();
  const snapshot = await result;
  assert.equal(snapshot.pages, 2);
  assert.deepEqual(snapshot.files.map((row) => row.artifact_id), ['left', 'right']);
  assert.equal(snapshot.resources.length, 1);
  assert.equal(snapshot.file_count, 2);
  await assert.rejects(readRunArtifactsSnapshot({ queryRunArtifacts: async (query) => query.cursor ? page({ snapshot_id: 'changed' }) : page({ has_more: true, next_cursor: '1' }) }, 'run', () => true), /same catalog snapshot/);
  await assert.rejects(readRunArtifactsSnapshot({ queryRunArtifacts: async () => page({ has_more: true, next_cursor: '1' }) }, 'run', () => true), /cursor did not advance/);
  await assert.rejects(readRunArtifactsSnapshot({ queryRunArtifacts: async () => page() }, 'run', () => false), (value) => value === ARTIFACT_READ_SUPERSEDED);
});

test('the actual fifty-file host boundary advances a decimal cursor under the same snapshot', async () => {
  const files = Array.from({ length: 51 }, (_, index) => ({ ...file(`file-${index}`), path: `file-${index}.txt` })), calls = [];
  const snapshot = await readRunArtifactsSnapshot({ queryRunArtifacts: async (query) => {
    calls.push(query);
    return parseRunArtifactsReply(page({ file_count: 51, uncommitted_count: 51, files: query.cursor ? files.slice(50) : files.slice(0, 50),
      has_more: !query.cursor, ...(query.cursor ? {} : { next_cursor: '50' }) }), query);
  } }, 'run', () => true);
  assert.deepEqual(calls, [{ run_id: 'run' }, { run_id: 'run', snapshot_id: 'snapshot', cursor: '50' }]);
  assert.equal(snapshot.files.length, 51); assert.equal(snapshot.file_count, 51);
  assert.throws(() => parseRunArtifactsReply(page({ has_more: true, next_cursor: 'NTA' }), { run_id: 'run' }));
});

test('actual Go evidence shapes retain bytes and coverage without inventing commit or exit facts', () => {
  // catalog_sources.go: readLogExports/readTranscriptExports/readJobOutputs;
  // seam.JobOutputCoverage serializes reservations even when zero and omits observed_through when absent.
  const retained = ['dag_log_export', 'conversation_transcript', 'job_output_export'].map((kind, index) => ({ artifact_id: `evidence-${index}`, group: 'evidence', kind: 'log',
    location_id: `location-${index}`, path: `C:/private/digest-${index}/retained-${index}.json`, display_path: `retained-${index}.json`, state: 'retained', version_id: `version-${index}`,
    sources: [{ source_id: `source-${index}`, source_kind: kind }], action: { kind: 'open', source_id: `source-${index}`, version_id: `version-${index}` } }));
  const coverage = { job_id: 'job', job_attempt_id: 'job-attempt', durable_through: 32, retained_bytes: 24, dropped_bytes: 8, reserved_bytes: 7, reserved_chunks: 1,
    closed: false, drain_complete: false, unknown_tail: true, loss_reasons: ['retention_limit'] };
  const parsed = parseRunArtifactsReply(page({ files: retained, resources: [{ resource_id: 'job', kind: 'job_output', label: 'Command output', coverage, sources: [{ source_id: 'job', source_kind: 'job_output', attempt_id: 'job-attempt' }] }] }), { run_id: 'run' });
  const displayed = projectRunArtifacts({ ...parsed, pages: 1 }).model.groups.find((group) => group.kind === 'evidence');
  assert.equal(displayed.rows.length, 3);
  assert.ok(displayed.rows.every((row) => row.state === undefined && row.action === 'open'));
  assert.deepEqual(displayed.rows.map((row) => row.path), ['retained-0.json', 'retained-1.json', 'retained-2.json']);
  assert.equal(parsed.files[0].path, 'C:/private/digest-0/retained-0.json');
  assert.deepEqual(parsed.resources[0].coverage, coverage);
  assert.equal(parsed.resources[0].coverage.observed_through, undefined);
  assert.throws(() => parseRunArtifactsReply(page({ files: [{ ...retained[0], state: 'committed' }] }), { run_id: 'run' }));
  assert.throws(() => parseRunArtifactsReply(page({ files: [{ ...retained[0], group: 'committed' }] }), { run_id: 'run' }));
  assert.throws(() => parseRunArtifactsReply(page({ files: [{ ...retained[0], exit_code: 0 }] }), { run_id: 'run' }));
  const command = { command_id: 'diff-open', run_id: 'run', snapshot_id: 'snapshot', artifact_id: 'file', source_id: 'proposal', action: 'diff', location_id: 'repo-left' };
  const loaded = { command_id: 'diff-open', run_id: 'run', artifact_id: 'file', source_id: 'proposal', effect: 'review_diff_loaded', state: 'loaded', location_id: 'repo-left',
    proposal_id: 'proposal', revision: 7, digest: 'exact-review-digest', path: 'same.txt', replayed: true,
    diff: { location_id: 'repo-left', path: 'same.txt', binary: false, added: 1, removed: 0, lines: [] } };
  assert.equal(parseRunArtifactsOpenReceipt(loaded, command).revision, 7);
  assert.equal(parseRunArtifactsOpenReceipt(loaded, command).replayed, true);
  assert.throws(() => parseRunArtifactsOpenReceipt({ ...loaded, revision: undefined }, command));
  assert.throws(() => parseRunArtifactsOpenReceipt({ ...loaded, location_id: 'repo-right' }, command));
});

test('typed aggregate keeps equal literal paths qualified and legacy workers stay workers', () => {
  const aggregate = parseReviewProposal(proposal), files = reviewManifest(aggregate);
  assert.equal(aggregate.task_id, undefined);
  assert.equal(aggregate.standing_agent_id, undefined);
  assert.deepEqual(files.map((file) => file.path), ['same.txt', 'same.txt']);
  assert.deepEqual(files.map((file) => file.location_id), ['left', 'right']);
  assert.notEqual(reviewFileKey(files[0]), reviewFileKey(files[1]));
  assert.equal(files[0].sources[0].digest, 'source-digest');
  const legacy = { proposal_id: 'worker-proposal', run_id: 'run', task_id: 'task', attempt_id: 'attempt', standing_agent_id: 'worker', intent: 'Worker change', state: 'proposed', revision: 1, created_at: '2026-10-18T16:00:00Z', repository: '/repo', base_commit: 'base', digest: 'worker-digest', files: [manifestFile] };
  assert.equal(parseReviewProposal(legacy).origin, undefined);
  assert.equal(parseReviewProposal(legacy).task_id, 'task');
  assert.throws(() => parseReviewProposal({ ...proposal, task_id: 'fake-worker' }));
  assert.throws(() => parseReviewProposal({ ...legacy, origin: { kind: 'unknown' } }));
  const unchanged = { ...manifestFile, disposition: 'unchanged', before_sha256: 'same', after_sha256: 'same', before_mode: '100644', after_mode: '100644', added: 0 };
  assert.equal(parseReviewProposal({ ...proposal, repository_captures: [{ ...proposal.repository_captures[0], files: [unchanged] }] }).repository_captures[0].files[0].disposition, 'unchanged');
  assert.throws(() => parseReviewProposal({ ...legacy, files: [unchanged] }));
});

test('exact location survives editor command retention and source-mismatched open receipts fail', () => {
  const command = { command_id: 'command', proposal_id: 'proposal', revision: 1, digest: 'digest', action: 'open_editor', path: 'same.txt', location_id: 'left' };
  const entry = { schema_version: 'gormlin.review.command-retention.v1', principal_id: 'operator', run_id: 'run', proposal_id: 'proposal', revision: 1, digest: 'digest', action: 'open_editor', command };
  assert.deepEqual(decodeEntry(encodeEntry(entry), 'operator').command, command);
  assert.equal(sameCommand(command, { ...command, location_id: 'right' }), false);
  const open = { command_id: 'open', run_id: 'run', snapshot_id: 'snapshot', artifact_id: 'file', source_id: 'source-2', action: 'open', version_id: 'retained' };
  const receipt = { command_id: 'open', run_id: 'run', artifact_id: 'file', source_id: 'source-2', effect: 'editor_launched', state: 'launched', path: '/retained/file' };
  assert.equal(parseRunArtifactsOpenReceipt(receipt, open).path, '/retained/file');
  assert.throws(() => parseRunArtifactsOpenReceipt({ ...receipt, source_id: 'source-1' }, open));
  assert.throws(() => parseRunArtifactsOpenReceipt({ ...receipt, effect: 'notification' }, open));
  assert.equal(parseRunArtifactsOpenReceipt({ ...receipt, effect: 'external_effect_unconfirmed', state: 'uncertain' }, open).state, 'uncertain');
  assert.equal(parseRunArtifactsOpenReceipt({ ...receipt, effect: '', state: 'failed', error_code: 'editor_unavailable' }, open).error_code, 'editor_unavailable');
});

test('one whole-run action retains every exact repository outcome and partial recovery without a fake aggregate commit', async () => {
  const vector = [
    { location_id: 'left', repository: '/left', snapshot_digest: 'left-digest', state: 'completed', commit: 'left-commit', ref: 'refs/heads/work', index_applied: true, working_applied: false },
    { location_id: 'right', repository: '/right', snapshot_digest: 'right-digest', state: 'not_applied', index_applied: false, working_applied: false, reason: 'The exact original ref and preimages are unchanged.' },
  ];
  const command = { command_id: 'approve-all', proposal_id: 'proposal', revision: 1, digest: 'aggregate-digest', action: 'approve' };
  const receipt = { task_id: 'actual-action-task', command_id: command.command_id, proposal_id: 'proposal', action: 'approve', state: 'partial', repository_results: vector };
  const client = reviewRequests(async (kind) => kind === 'command' ? receipt : { proposal: { ...proposal, state: 'partially_landed' }, actions: [receipt], has_more: false,
    recovery: { state: 'partially_landed', reason: 'One exact repository landed; the other did not.', repository_results: vector } });
  assert.deepEqual((await client.reviewCommand(command)).repository_results, vector);
  const observed = await client.reviewQuery({ action: 'recovery', proposal_id: 'proposal' });
  assert.equal(observed.proposal.state, 'partially_landed');
  assert.equal(observed.actions[0].commit, undefined);
  assert.deepEqual(observed.recovery.repository_results, vector);
  const entry = { schema_version: 'gormlin.review.command-retention.v1', principal_id: 'operator', run_id: 'run', proposal_id: 'proposal', revision: 1, digest: 'aggregate-digest', action: 'approve', command, receipt };
  assert.deepEqual(decodeEntry(encodeEntry(entry), 'operator').receipt.repository_results, vector);
  for (const state of ['proposed', 'failed', 'uncertain', 'partially_landed']) assert.equal(canApproveReview(parseReviewProposal({ ...proposal, state })), true);
  for (const state of ['landed', 'partially_landed', 'partially_reverted', 'revert_uncertain']) assert.equal(canRevertReview(parseReviewProposal({ ...proposal, state })), true);
  const worker = { ...proposal, origin: undefined, repository_captures: undefined, task_id: 'task', attempt_id: 'attempt', standing_agent_id: 'worker', repository: '/repo', base_commit: 'base', files: [manifestFile], state: 'failed' };
  assert.equal(canApproveReview(parseReviewProposal(worker)), false);
  assert.equal(canRevertReview(parseReviewProposal({ ...worker, state: 'uncertain' })), false);
  assert.throws(() => parseReviewRepositoryResults([vector[0], vector[0]]));
  assert.throws(() => parseReviewRepositoryResults([{ ...vector[0], index_applied: 'yes' }]));
  const mismatched = reviewRequests(async () => ({ proposal, actions: [{ ...receipt, repository_results: [{ ...vector[0], snapshot_digest: 'another-capture' }, vector[1]] }], has_more: false }));
  await assert.rejects(mismatched.reviewQuery({ action: 'proposal', proposal_id: 'proposal' }), /invalid changeset review observation/);
});
