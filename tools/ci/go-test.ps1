$packages = @(go list ./...)
if ($LASTEXITCODE -ne 0) { throw "go list ./... failed: $LASTEXITCODE" }
if ($packages.Count -eq 0) { throw "go list ./... returned no packages; refusing to report an empty gate as green" }
# One package per go test run: packages that share machine resources
# interfere when run together under load. Failures are collected so
# every package still runs and the step names all the red ones.
# go test exits 0 for a package with no test files, a _test.go with no
# tests, benchmarks only, or only skipped tests. So each package runs with
# -json and the step counts a pass event only for a test the go tool saw
# start (a run event for the same test): once the testing package runs,
# test2json frames its own lines, and a TestMain that prints a PASS line
# and exits before m.Run never produces a run event. The step refuses a run
# where no test passed anywhere. The log shows the tests' output without
# the per-test RUN/PASS chatter. -count=1 because setup-go restores the
# build cache, test results included, between runs, and Go's cache key
# covers files and env vars only: a cached pass can stand in for a test
# that would skip today because a service it probes is gone.
$failed = @()
$passedTests = 0
foreach ($pkg in $packages) {
  Write-Host "==> go test -json -count=1 -timeout 10m $pkg"
  $started = @{}
  $lastRun = '<none>'
  go test -json -count=1 -timeout 10m $pkg 2>&1 | ForEach-Object {
    $line = "$_"
    $event = $null
    try { $event = $line | ConvertFrom-Json -ErrorAction Stop } catch { Write-Host $line; return }
    if ($event.Action -eq 'run' -and $event.Test) {
      $started["$($event.Package) $($event.Test)"] = $true
      $lastRun = $event.Test
      return
    }
    if ($event.Action -eq 'pass' -and $event.Test) {
      if ($started.ContainsKey("$($event.Package) $($event.Test)")) { $passedTests += 1 }
      return
    }
    if ($event.Action -eq 'build-output' -and $event.Output) { Write-Host $event.Output.TrimEnd("`r", "`n"); return }
    if ($event.Action -ne 'output' -or -not $event.Output) { return }
    $text = $event.Output.TrimEnd("`r", "`n")
    if ($text -match '^\s*(=== (RUN|PAUSE|CONT|NAME)|--- PASS: )') { return }
    Write-Host $text
  }
  if ($LASTEXITCODE -ne 0) {
    $failed += $pkg
    Write-Host "TEST FAIL: $pkg exit=$LASTEXITCODE tests_started=$($started.Count) last_started=$lastRun"
  }
}
Write-Host "go test: $($packages.Count - $failed.Count)/$($packages.Count) packages passed, $passedTests tests passed"
if ($failed.Count -eq 0 -and $passedTests -eq 0) { throw "go test passed no tests in any package; refusing to report an empty gate as green" }
if ($failed.Count -gt 0) {
  Write-Host "go test failed for:"
  $failed | ForEach-Object { Write-Host "  $_" }
  throw "go test failed for $($failed.Count) package(s)"
}
