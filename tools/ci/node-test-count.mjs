// A node --test reporter for CI's empty-gate check. It writes one JSON line:
//   {"real_passed": N, "files_with_tests": N}
// Each test file runs in its own process and reports a test:summary event whose
// data.file names it (Node documents file as undefined only for the summary of
// several files). That per-file summary is the child's own count, so its
// counts.passed already leaves out skip, todo and describe() suites, and a test
// file that declares nothing sends no per-file summary at all (the runner only
// reports a stand-in pass named after the file). real_passed is the sum of the
// per-file passed counts; nothing here guesses from test names or positions.
export default async function* nodeTestCount(source) {
  let realPassed = 0;
  let filesWithTests = 0;
  for await (const event of source) {
    if (event.type !== 'test:summary' || !event.data?.file) continue;
    filesWithTests += 1;
    realPassed += Number(event.data.counts?.passed ?? 0);
  }
  yield JSON.stringify({ real_passed: realPassed, files_with_tests: filesWithTests }) + '\n';
}
