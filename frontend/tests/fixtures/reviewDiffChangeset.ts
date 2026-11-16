import type { ReviewDiffLine, ReviewFile, ReviewFileDiff, ReviewProposal } from '../../src/bridge/generated/review.gen';

/** One line of an edit script: kept, removed from the old file, or added to the new one. */
interface Op { readonly op: ' ' | '-' | '+'; readonly text: string }
const keep = (text: string): Op => ({ op: ' ', text });
const drop = (text: string): Op => ({ op: '-', text });
const add = (text: string): Op => ({ op: '+', text });
const change = (before: string, after: string): Op[] => [drop(before), add(after)];

const CONTEXT = 3;
const FUNCNAME = /^[A-Za-z_$]/;

/**
 * Unified hunks with three lines of context, numbered and headed the way
 * `git diff --unified=3` and the host's parser produce them (internal/review/diff.go).
 */
function unified(ops: readonly Op[]): ReviewDiffLine[] {
  const changed = ops.flatMap((op, index) => op.op === ' ' ? [] : [index]);
  const groups: [number, number][] = [];
  for (const index of changed) {
    const last = groups[groups.length - 1];
    if (last && index - CONTEXT <= last[1] + 1) last[1] = Math.min(ops.length - 1, index + CONTEXT);
    else groups.push([Math.max(0, index - CONTEXT), Math.min(ops.length - 1, index + CONTEXT)]);
  }
  const oldAt: number[] = [], newAt: number[] = [];
  let oldLine = 1, newLine = 1;
  for (const op of ops) { oldAt.push(oldLine); newAt.push(newLine); if (op.op !== '+') oldLine++; if (op.op !== '-') newLine++; }
  const out: ReviewDiffLine[] = [];
  for (const [start, end] of groups) {
    const slice = ops.slice(start, end + 1);
    const oldCount = slice.filter((op) => op.op !== '+').length, newCount = slice.filter((op) => op.op !== '-').length;
    const range = (at: number, count: number) => `${count === 0 ? at - 1 : at}${count === 1 ? '' : `,${count}`}`;
    let heading = '';
    for (let index = start - 1; index >= 0; index--) if (ops[index].op !== '+' && FUNCNAME.test(ops[index].text)) { heading = ` ${ops[index].text.slice(0, 80)}`; break; }
    out.push({ kind: 'hunk', text: `@@ -${range(oldAt[start], oldCount)} +${range(newAt[start], newCount)} @@${heading}` });
    for (let index = start; index <= end; index++) {
      const op = ops[index];
      if (op.op === ' ') out.push({ kind: 'context', text: op.text, old_line: oldAt[index], new_line: newAt[index] });
      else if (op.op === '-') out.push({ kind: 'removed', text: op.text, old_line: oldAt[index] });
      else out.push({ kind: 'added', text: op.text, new_line: newAt[index] });
    }
  }
  return out;
}

const rotation: Op[] = [
  ...['package sessionpersist', '', 'import (', '\t"context"', '\t"fmt"', '\t"os"', ')', '',
    '// rotateIndex closes the current index generation and opens the next one.',
    'func (s *Store) rotateIndex(ctx context.Context) error {', '\tgen := s.currentGeneration()'].map(keep),
  drop('\tif err := os.Remove(s.indexPath(gen)); err != nil {'), drop('\t\treturn fmt.Errorf("rotate: %w", err)'), drop('\t}'),
  add('\t// Keep the outgoing generation: it is the only record of what the last run saw.'),
  add('\tprev := s.indexPath(gen)'), add('\tkeep := prev + ".preserved"'),
  add('\tif err := os.Rename(prev, keep); err != nil && !os.IsNotExist(err) {'),
  add('\t\treturn fmt.Errorf("rotate: preserve %s: %w", prev, err)'), add('\t}'),
  ...['', '\tnext := gen + 1'].map(keep),
  ...change('\tf, err := os.Create(s.indexPath(next))', '\tf, err := os.OpenFile(s.indexPath(next), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)'),
  keep('\tif err != nil {'),
  ...change('\t\treturn err', '\t\treturn fmt.Errorf("rotate: open gen %d: %w", next, err)'),
  ...['\t}', '\tdefer f.Close()', '\ts.setGeneration(next)', '\treturn s.writeHeader(ctx, f, next)', '}', '',
    '// currentGeneration reads the generation the index was last rotated to.',
    'func (s *Store) currentGeneration() int {', '\ts.mu.Lock()', '\tdefer s.mu.Unlock()', '\treturn s.gen', '}'].map(keep),
];

const preserved: Op[] = ['package sessionpersist', '', 'import (', '\t"os"', '\t"path/filepath"', '\t"sort"', '\t"strings"', ')', '',
  '// preservedGenerations lists the index generations kept by rotation, oldest first.',
  'func (s *Store) preservedGenerations() ([]string, error) {',
  '\tmatches, err := filepath.Glob(filepath.Join(s.dir, "index-*.preserved"))', '\tif err != nil {', '\t\treturn nil, err', '\t}',
  '\tsort.Strings(matches)', '\treturn matches, nil', '}', '',
  '// dropPreserved removes one kept generation once its replay has been confirmed.',
  'func (s *Store) dropPreserved(path string) error {',
  '\tif !strings.HasSuffix(path, ".preserved") {', '\t\treturn os.ErrInvalid', '\t}', '\treturn os.Remove(path)', '}'].map(add);

const FIELDS = ['Title', 'Model', 'Effort', 'Account', 'Workspace', 'Started', 'Ended', 'Tokens', 'Cost', 'Parent', 'Branch', 'Digest'];
const longBefore = 'var reservedNames = regexp.MustCompile(`^(?:index|manifest|journal|lock|tmp|backup|preserved|current|next|previous|head)(?:-[0-9]+)?(?:\\.json)?$`)';
const longAfter = 'var reservedNames = regexp.MustCompile(`^(?:index|manifest|journal|lock|tmp|backup|preserved|current|next|previous|head|tail|snapshot|checkpoint|rollback|archive|quarantine|staging|scratch|upload|download|export|import|replay|audit)(?:-(?:[0-9]+|[0-9]+\\.[0-9]+|g[0-9a-f]{7,40}))?(?:\\.(?:json|jsonl|ndjson|bin|idx|lock|tmp|bak|old|new|part))?$`) // names a rotation may never claim, including every replay and quarantine artefact';

/** About 600 lines: a rename through the first two thirds, then scattered edits, and one very long line. */
function manifest(): Op[] {
  const ops: Op[] = [...['package sessionpersist', '', 'import (', '\t"encoding/json"', '\t"fmt"', '\t"os"', '\t"regexp"'].map(keep), add('\t"strings"'),
    ...[')', '', '// Manifest records what each index generation holds.', 'type Manifest struct {'].map(keep),
    ...change('\tentries map[int]manifestEntry', '\tgenerations map[int]manifestEntry'), keep('}'), keep('')];
  ops.push(...change(longBefore, longAfter), keep(''));
  for (let block = 0; block < 60; block++) {
    const field = FIELDS[block % FIELDS.length] + (block < FIELDS.length ? '' : String(Math.floor(block / FIELDS.length) + 1));
    const lower = field.charAt(0).toLowerCase() + field.slice(1);
    const lines = [`// ${field} reports the ${lower} recorded for generation g.`, `func (m *Manifest) ${field}(g int) (string, error) {`,
      '\tentry, ok := m.entries[g]', '\tif !ok {', `\t\treturn "", fmt.Errorf("manifest: generation %d has no ${lower}", g)`, '\t}',
      `\treturn entry.${field}, nil`, '}', '', ''];
    if (block < 40) {
      ops.push(...change(lines[0], `// ${field} returns the ${lower} recorded for generation g, or an error naming the generation.`), keep(lines[1]),
        ...change(lines[2], '\tentry, ok := m.generations[g]'), keep(lines[3]),
        ...change(lines[4], `\t\treturn "", fmt.Errorf("manifest: no ${lower} recorded for generation %d", g)`), ...lines.slice(5).map(keep));
    } else if (block === 44) {
      ops.push(...lines.slice(0, 6).map(keep), add(`\tif entry.${field} == "" {`), add(`\t\treturn "", fmt.Errorf("manifest: generation %d has an empty ${lower}", g)`), add('\t}'), ...lines.slice(6).map(keep));
    } else if (block === 51) {
      ops.push(...lines.slice(0, 8).map(drop), ...lines.slice(8).map(keep));
    } else if (block % 4 === 0) {
      ops.push(...lines.slice(0, 6).map(keep), ...change(lines[6], `\treturn strings.TrimSpace(entry.${field}), nil`), ...lines.slice(7).map(keep));
    } else ops.push(...lines.map(keep));
  }
  ops.push(keep('// Save writes the manifest beside the index it describes.'), keep('func (m *Manifest) Save(path string) error {'),
    ...change('\tdata, err := json.Marshal(m.entries)', '\tdata, err := json.Marshal(m.generations)'),
    ...['\tif err != nil {', '\t\treturn err', '\t}', '\treturn os.WriteFile(path, data, 0o600)', '}'].map(keep));
  return ops;
}

function file(path: string, disposition: ReviewFile['disposition'], ops: readonly Op[], noNewlineAtEnd = false): { file: ReviewFile; diff: ReviewFileDiff } {
  const lines = unified(ops);
  if (noNewlineAtEnd) lines.push({ kind: 'note', text: 'No newline at end of file' });
  const added = ops.filter((op) => op.op === '+').length, removed = ops.filter((op) => op.op === '-').length;
  const sha = (seed: string) => Array.from({ length: 64 }, (_, index) => '0123456789abcdef'[(seed.charCodeAt(index % seed.length) + index) % 16]).join('');
  return { file: { path, disposition, before_sha256: disposition === 'added' ? '' : sha(`${path}:before`), after_sha256: sha(`${path}:after`),
    before_mode: disposition === 'added' ? '' : '100644', after_mode: '100644', binary: false, added, removed },
  diff: { path, binary: false, added, removed, lines } };
}

export const changesetFiles = [
  file('internal/agent/sessionpersist/index_rotation.go', 'modified', rotation),
  file('internal/agent/sessionpersist/preserved.go', 'added', preserved, true),
  file('internal/agent/sessionpersist/manifest.go', 'modified', manifest()),
];

export const changesetProposal: ReviewProposal = {
  proposal_id: 'fixture-proposal', run_id: 'fixture-run', task_id: 'fixture-task', attempt_id: 'fixture-attempt',
  standing_agent_id: 'fixture-agent', agent_display_name: 'go-luna', task_title: 'Keep rotated index generations',
  intent: 'Preserve the rotated session index', state: 'proposed', needs_person: true, revision: 1, created_at: '2026-11-15T14:14:00Z',
  repository: 'gormlin', base_commit: '4f1c2e9a7b3d5f60812c4e6a9b0d1f2e3a4b5c6d', digest: 'fixture-digest',
  files: changesetFiles.map((entry) => entry.file),
};

export const changesetDiffs: ReadonlyMap<string, ReviewFileDiff> = new Map(changesetFiles.map((entry) => [entry.file.path, entry.diff]));
