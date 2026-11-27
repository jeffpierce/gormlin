// A node --test reporter for CI's empty-gate check. It writes one JSON line:
//   {"real_passed": N, "files_with_tests": N, "empty_files": ["path", ...]}
// Each test file runs in its own process and reports a test:summary event whose
// data.file names it (Node documents file as undefined only for the summary of
// several files). That per-file summary is the child's own count, so its
// counts.passed already leaves out skip, todo and describe() suites. A test file
// that declares nothing sends no per-file summary at all: the runner just reports
// a stand-in pass named after the file. real_passed is the sum of the per-file
// passed counts. empty_files (a warning only; it never changes the count) lists
// files with no summary of their own whose top-level pass is named after the file
// itself, so a test registered from an imported helper is not mistaken for one.
import path from 'node:path';

const rel = (file) => path.relative(process.cwd(), String(file)).replaceAll('\\', '/');

export default async function* nodeTestCount(source) {
  let realPassed = 0;
  const summarized = new Set();
  const standIns = new Set();
  for await (const event of source) {
    const data = event.data ?? {};
    if (event.type === 'test:summary') {
      if (data.file) {
        summarized.add(rel(data.file));
        realPassed += Number(data.counts?.passed ?? 0);
      }
      continue;
    }
    if (event.type === 'test:pass' && data.file && data.nesting === 0 && String(data.name).replaceAll('\\', '/') === rel(data.file)) {
      standIns.add(rel(data.file));
    }
  }
  const emptyFiles = [...standIns].filter((file) => !summarized.has(file)).sort();
  yield JSON.stringify({ real_passed: realPassed, files_with_tests: summarized.size, empty_files: emptyFiles }) + '\n';
}
