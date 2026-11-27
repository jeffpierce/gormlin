// A node --test reporter for CI's empty-gate check. It writes one JSON line:
//   {"real_passed": N, "failed": N, "empty_files": ["path", ...]}
// real_passed counts passing tests that actually ran a test body: not skipped,
// not todo, not a describe() suite, and not the stand-in point Node reports for
// a test file that declared no tests at all. Node gives that stand-in the file's
// own path as its name and places it at line 1, column 1; a real test() call
// can't sit at 1:1 because its import comes first.
import path from 'node:path';

function isFileStandIn(data) {
  if (data.line !== 1 || data.column !== 1 || !data.file) return false;
  const name = String(data.name).replaceAll('\\', '/');
  const file = String(data.file).replaceAll('\\', '/');
  return file.endsWith('/' + name) || path.basename(file) === name;
}

export default async function* nodeTestCount(source) {
  let realPassed = 0;
  let failed = 0;
  const emptyFiles = [];
  for await (const event of source) {
    const data = event.data;
    if (event.type === 'test:fail') {
      failed += 1;
      continue;
    }
    if (event.type !== 'test:pass') continue;
    if (data.skip || data.todo) continue;
    if (data.details?.type === 'suite') continue;
    if (isFileStandIn(data)) {
      emptyFiles.push(String(data.name).replaceAll('\\', '/'));
      continue;
    }
    realPassed += 1;
  }
  yield JSON.stringify({ real_passed: realPassed, failed, empty_files: emptyFiles }) + '\n';
}
