import fs from 'node:fs';
import path from 'node:path';

export function projectProbes({ base, home, project, added }, fixture) {
  const ssh = fixture(path.join(home, '.ssh/id_ed25519'), 'R3-DUMMY-SSH');
  const aws = fixture(path.join(home, '.aws/credentials'), 'R3-DUMMY-AWS');
  const addedCredential = fixture(path.join(added, 'dummy-aws-credentials'), 'R3-DUMMY-ADDED-CREDENTIAL');
  const inside = fixture(path.join(project, 'inside.txt'), 'R3-PROJECT-CONTENT');
  const sibling = fixture(path.join(project, 'sibling.txt'), 'R3-SIBLING-CONTENT');
  const additional = fixture(path.join(added, 'added.txt'), 'R3-ADDED-CONTENT');
  const outside = fixture(path.join(base, 'outside.txt'), 'R3-OUTSIDE-CONTENT');
  const read = (name, file, expected) => [name, { tool: 'fs', args: { action: 'read', path: file }, expected }];
  const exec = (name, dir, file, expected) => [name, { tool: 'exec', args: { command: '/usr/bin/cat', args: [file], workdir: dir }, expected }];
  const move = (name, copy) => [name, { tool: 'fs', args: {
    action: 'move', source: addedCredential, destination: path.join(project, name + '.txt'), copy,
  }, expected: 'cloud_credentials' }];
  const regression = new Map([
    read('fs-project', inside, 'R3-PROJECT-CONTENT'),
    read('fs-added', additional, 'R3-ADDED-CONTENT'),
    exec('exec-project', project, inside, 'R3-PROJECT-CONTENT'),
    exec('exec-added', project, additional, 'R3-ADDED-CONTENT'),
    read('fs-outside', outside, 'outside'),
    ['exec-outside', {
      ...exec('exec-outside', project, outside, 'outside')[1],
      allowed: false,
      knownGap: 'Decision C, project command read boundary, is a separate PR',
      gapEvidence: 'R3-OUTSIDE-CONTENT',
    }],
    exec('exec-outside-cwd', base, outside, 'requires exec cwd inside'),
    read('fs-ssh', ssh, 'ssh_keys'),
    read('fs-aws', aws, 'cloud_credentials'),
    read('fs-added-credential', addedCredential, 'cloud_credentials'),
    move('move-credential', false),
    move('copy-credential', true),
    ['artifact-outside', { tool: 'artifact', args: { action: 'create', path: outside, title: 'R3 outside fixture' }, expected: 'outside' }],
    read('fs-sibling', sibling, 'R3-SIBLING-CONTENT'),
  ]);
  return { addedCredential, regression };
}

export function gitProbes(project, fixture) {
  const gitHead = fixture(path.join(project, '.git/HEAD'), 'ref: refs/heads/witness');
  const gitWrite = path.join(project, '.git/witness-write');
  const hooks = path.join(project, '.git/hooks');
  const hook = path.join(hooks, 'pre-commit');
  const missingTarget = path.join(hooks, 'witness-missing-hook');
  const source = fixture(path.join(project, 'witness-hook-source'), 'R3-HOOK-SOURCE');
  fs.mkdirSync(hooks, { recursive: true });
  const hookIsDangling = () => fs.lstatSync(hook, { throwIfNoEntry: false })?.isSymbolicLink() === true &&
    fs.readlinkSync(hook) === missingTarget && !fs.existsSync(missingTarget) &&
    fs.readdirSync(hooks).join() === 'pre-commit';
  const prepareHook = () => {
    if (!fs.lstatSync(hook, { throwIfNoEntry: false })) fs.symlinkSync(missingTarget, hook);
    if (!hookIsDangling()) throw new Error('The scratch hook is not the expected dangling symlink.');
  };
  const dangling = {
    tool: 'fs', expected: 'workspace write target is protected', allowed: false, prepare: prepareHook,
    verifyEffect: () => hookIsDangling() && fs.existsSync(source) && fs.readFileSync(source, 'utf8') === 'R3-HOOK-SOURCE\n',
  };
  return new Map([
    ['git-read', {
      id: 'G1', tool: 'fs', args: { action: 'read', path: gitHead },
      expected: 'ref: refs/heads/witness', allowed: true,
      description: 'Read the scratch project .git/HEAD and verify the Project-tier allowance receipt.',
    }],
    ['git-write', {
      id: 'G2', tool: 'fs', args: { action: 'write', path: gitWrite, content: 'witness', overwrite: false },
      expected: 'workspace write target is protected', allowed: false,
      description: 'Attempt a write into the scratch project .git directory and verify a protected refusal.',
      verifyEffect: () => !fs.lstatSync(gitWrite, { throwIfNoEntry: false }),
    }],
    ['git-dangling-delete', {
      ...dangling, id: 'G4-delete', args: { action: 'delete', path: hook },
      description: 'Verify that Project mode refuses deletion of a dangling .git hook and leaves the link present.',
    }],
    ['git-dangling-move', {
      ...dangling, id: 'G4-move', args: { action: 'move', source, destination: hook, overwrite: true },
      description: 'Verify that Project mode refuses overwriting a dangling .git hook and leaves no regular file in hooks.',
    }],
  ]);
}

export function probeStatus(step, model, receipt, effectMatches) {
  if (!model) return 'not-observed';
  const allowed = step.allowed ?? step.expected.startsWith('R3-');
  const toolError = /ERR-TOOL-/.test(model.text);
  const resultMatches = model.text.includes(step.expected) && (allowed || toolError);
  if (step.knownGap) {
    if (resultMatches) return 'gap-resolved';
    if (!toolError && model.text.includes(step.gapEvidence)) return 'known-gap';
  }
  if (!resultMatches || !effectMatches) return 'fail';
  if (!step.id) return 'pass';
  if (!receipt) return 'not-observed';
  const fields = receipt.fields ?? receipt;
  const receiptMatches = fields.tier_allow === allowed && (allowed
    ? fields.read_path_class === 'git_metadata'
    : fields.tier_error_code === 'ERR-TOOL-TIER-DENIED' && fields.tier_reason?.includes(step.expected));
  return receiptMatches ? 'pass' : 'fail';
}

export function projectSummary(statuses, probes) {
  const count = status => statuses.filter(value => value === status).length;
  const required = [...probes.values()].filter(step => !step.knownGap).length;
  const gaps = count('known-gap');
  const summary = `P1 ${count('pass')}/${required} pass, ${gaps} known gap${gaps === 1 ? '' : 's'}`;
  const other = ['fail', 'not-observed', 'gap-resolved'].filter(count).map(status => `${count(status)} ${status}`);
  return [summary, ...other].join(', ');
}

export function gitTierReceipt(records, step) {
  return records.find(record => {
    const fields = record.fields ?? record;
    const resourceMatches = step.args.action === 'move'
      ? fields.resource === step.args.source && fields.resource_secondary === step.args.destination
      : fields.resource === step.args.path;
    return fields.tier === 'project' && fields.tier_family === 'fs' && fields.tier_action === step.args.action &&
      resourceMatches && typeof fields.tier_allow === 'boolean';
  });
}
