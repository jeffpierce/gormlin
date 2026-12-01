import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { worktreeOfferLabel } from '../src/dag/worktreeOfferLabel.mjs';

test('oversized changeset is shown as not offered for review', () => {
  assert.equal(worktreeOfferLabel('offer_failed', 'ERR-REVIEW-CHANGESET-TOO-LARGE: not offered for review: 65 files, the limit is 64; the branch is kept', 'offer failed'), 'Not offered for review');
  assert.equal(worktreeOfferLabel('offer_failed', 'ERR-REVIEW-GIT: git failed', 'offer failed'), 'offer failed');
  for (const view of ['../src/control-plane/DAGJobsTaskDetails.tsx', '../src/dag/DAGRuns.tsx']) {
    const source = readFileSync(new URL(view, import.meta.url), 'utf8');
    assert.match(source, /worktreeOfferLabel\(attempt\.worktree\.state,\s*attempt\.worktree\.error,/);
  }
});
