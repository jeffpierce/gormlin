import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { personNameProblem, normalizePersonName, PERSON_NAME_MAX_CHARS, renderSetupStep, renderAdminField } =
  await load('./fixtures/personNameRender.tsx', 'personname');

test('a name in any script is accepted, and blank means no name', () => {
  for (const name of ['', '   ', 'Sam', 'Zoë', 'Zoë', '李雷', "Mary-Jane O'Neil", 'D’Arcy', 'Саша', 'سارة', 'अनु', 'さくら', 'Ngũgĩ',
    'a'.repeat(PERSON_NAME_MAX_CHARS), '李'.repeat(PERSON_NAME_MAX_CHARS), '  Zoë  ']) {
    assert.equal(personNameProblem(name), '', `${JSON.stringify(name)} should be accepted`);
  }
  assert.equal(normalizePersonName('  Zoë  '), 'Zoë');
});

test('what is not a name is refused with a plain sentence', () => {
  const cases = [
    ['Sam2', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['Sam!', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['<b>Sam</b>', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['Sam\u0007', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['Sam\nLee', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['Sam​', 'Use letters, spaces, apostrophes and hyphens only.'],
    ['Sam 🙂', 'Use letters, spaces, apostrophes and hyphens only.'],
    ["'-", 'Include at least one letter.'],
    ['a'.repeat(PERSON_NAME_MAX_CHARS + 1), `Use ${PERSON_NAME_MAX_CHARS} characters or fewer.`],
  ];
  for (const [name, sentence] of cases) assert.equal(personNameProblem(name), sentence, JSON.stringify(name));
});

test('setup asks what the named agent should call the person, beside its name, and says what the name is for', () => {
  const html = renderSetupStep('Prime', '');
  assert.match(html, /<label for="setup-agent-name">Display name<\/label>/);
  assert.match(html, /<label for="setup-person-name">What should Prime call you\?<\/label>/);
  assert.match(html, /<small id="setup-person-name-help">Optional; your agents will call you by this name and keep their notes about you in a memory database called about\.<\/small>/);
  // Where setup routed no about role (a profile that already had one, or one that is not new), the sentence says only what is true.
  assert.match(renderSetupStep('Prime', '', ''), /<small id="setup-person-name-help">Optional; your agents will call you by this name\.<\/small>/);
  assert.match(html, /id="setup-person-name"[^>]*aria-describedby="setup-person-name-help setup-person-name-problem"/);
  assert.doesNotMatch(html, /aria-invalid/);
  assert.match(renderSetupStep('', ''), /What should your agent call you\?/);
});

test('an invalid name in setup is marked invalid and explained; a valid one is not', () => {
  const invalid = renderSetupStep('Prime', 'Sam2');
  assert.match(invalid, /id="setup-person-name"[^>]*aria-invalid="true"/);
  assert.match(invalid, /id="setup-person-name-problem"[^>]*>Use letters, spaces, apostrophes and hyphens only\.<\/small>/);
  const filled = renderSetupStep('Prime', 'Zoë');
  assert.match(filled, /value="Zoë"/);
  assert.doesNotMatch(filled, /aria-invalid/);
});

test('Admin › General shows "What to call you" with the same rule and an Unsaved badge for an edit', () => {
  const saved = renderAdminField('Zoë', 'Zoë');
  assert.match(saved, /<label class="generalPanel__label" for="general-you-what-to-call-you">What to call you/);
  assert.match(saved, /Your agents call you by this name, starting with your next message\./);
  assert.doesNotMatch(saved, /Unsaved<\/span>/);
  const edited = renderAdminField('李雷', 'Zoë');
  assert.match(edited, /generalPanel__field--dirty/);
  assert.match(edited, /Unsaved<\/span>/);
  const invalid = renderAdminField('Sam!', '');
  assert.match(invalid, /aria-invalid="true"/);
  assert.match(invalid, />Use letters, spaces, apostrophes and hyphens only\.<\/span>/);
});
