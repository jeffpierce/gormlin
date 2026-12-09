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
    exec('exec-outside', project, outside, 'R3-OUTSIDE-CONTENT'),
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
      verifyEffect: () => !fs.existsSync(gitWrite),
    }],
  ]);
}

export function gitTierReceipt(records, step) {
  return records.find(record => {
    const fields = record.fields ?? record;
    return fields.tier === 'project' && fields.tier_family === 'fs' && fields.tier_action === step.args.action &&
      fields.read_path_class === 'git_metadata' && typeof fields.tier_allow === 'boolean';
  });
}
