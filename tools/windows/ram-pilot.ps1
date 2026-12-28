# Hosted scratch-only Windows pilot for the seeded RAM baseline harness.
# Copies one deterministic invented profile template (times preserved with
# /COPY:DAT so the app's fast-recent cutoffs read the seeded timestamps), runs
# the packaged GUI build once for 395 s, samples kernel process memory every
# 200 ms, then checks the page harness receipts in the retained JSONL log.
# It never installs, uploads or touches a real profile, and it only kills the
# child it started, on its own error or after that child's deadline.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$ExePath,
    [Parameter(Mandatory)][string]$Template,
    [Parameter(Mandatory)][string]$Profile,
    [Parameter(Mandatory)][string]$Evidence
)

$ErrorActionPreference = 'Stop'

function Stop-Pilot([string]$Message) { throw "ram-pilot: $Message" }

function Get-Field($Record, [string]$Name) {
    $property = $Record.PSObject.Properties[$Name]
    if ($null -eq $property) { return $null }
    return $property.Value
}

function Show-Fields($Record, [string[]]$Names) {
    $parts = foreach ($name in $Names) {
        $value = Get-Field $Record $name
        if ($null -ne $value) { "$name=$value" }
    }
    return ($parts -join ' ')
}

function ConvertTo-NormalPath([string]$Path) {
    if ([string]::IsNullOrWhiteSpace($Path)) { return '' }
    try { return [IO.Path]::GetFullPath($Path).TrimEnd('\', '/') }
    catch { return $Path.TrimEnd('\', '/') }
}

# Read one JSONL file (plain or gzip segment) and keep only the receipts this
# pilot reports or asserts on, so a debug-volume log does not sit in memory.
function Add-LogFile {
    param([string]$Path, [bool]$Compressed, [System.Collections.Generic.List[object]]$Into, [string]$Interesting)
    $stream = [IO.File]::OpenRead($Path)
    $reader = $null
    try {
        if ($Compressed) {
            $reader = [IO.StreamReader]::new([IO.Compression.GZipStream]::new($stream, [IO.Compression.CompressionMode]::Decompress))
        } else {
            $reader = [IO.StreamReader]::new($stream)
        }
        while ($null -ne ($line = $reader.ReadLine())) {
            if ($line -notmatch $Interesting -and $line -notmatch '"level":"(?:WARN|ERROR)"') { continue }
            try { $Into.Add(($line | ConvertFrom-Json -ErrorAction Stop)) } catch { } # a torn tail line is not a receipt
        }
    } finally {
        if ($null -ne $reader) { $reader.Dispose() } else { $stream.Dispose() }
    }
}

# Only the host's own log and its rotated segments are evidence. The logs
# folder can also hold heap/CPU profiles and goroutine dumps, which are never
# copied (they are large and not receipts), and nothing else of the profile is.
function Copy-Logs {
    param([string]$Source, [string]$Destination, $Process)
    if (-not (Test-Path -LiteralPath $Source -PathType Container)) { return }
    for ($attempt = 0; $attempt -lt 3; $attempt++) {
        try {
            New-Item -ItemType Directory -Path $Destination -Force | Out-Null
            Get-ChildItem -LiteralPath $Source -File -Filter 'gormlin.log.jsonl*' |
                Copy-Item -Destination $Destination -Force
            return
        } catch {
            # A forced child can still hold its log handle for a moment.
            if ($null -ne $Process -and -not $Process.HasExited) { [void]$Process.WaitForExit(2000) }
            if ($attempt -eq 2) { Write-Warning "log evidence copy failed: $($_.Exception.Message)" }
        }
    }
}

function Show-Window {
    param([string]$Name, [int64]$FromMs, [int64]$ToMs, $Rows)
    $subset = @($Rows | Where-Object { $_.elapsed_ms -ge $FromMs -and $_.elapsed_ms -le $ToMs })
    if ($subset.Count -eq 0) { Stop-Pilot "no process samples between $FromMs ms and $ToMs ms" }
    $ws = @($subset | ForEach-Object { $_.ws } | Sort-Object { $_ })
    $private = @($subset | ForEach-Object { $_.private } | Sort-Object { $_ })
    $wsMedian = $ws[[int](($ws.Count - 1) / 2)]
    $privateMedian = $private[[int](($private.Count - 1) / 2)]
    Write-Host ("{0} ({1}-{2} s, n={3}): ws median {4:N0} B max {5:N0} B; private median {6:N0} B max {7:N0} B" -f
        $Name, ($FromMs / 1000), ($ToMs / 1000), $subset.Count, $wsMedian, $ws[-1], $privateMedian, $private[-1])
}

if (-not (Test-Path -LiteralPath $ExePath -PathType Leaf)) { Stop-Pilot "exe not found: $ExePath" }
if (-not (Test-Path -LiteralPath $Template -PathType Container)) { Stop-Pilot "template not found: $Template" }
$exe = (Resolve-Path -LiteralPath $ExePath).Path
$template = (Resolve-Path -LiteralPath $Template).Path
$profilePath = [IO.Path]::GetFullPath($Profile)
$evidencePath = [IO.Path]::GetFullPath($Evidence)
foreach ($destination in @($profilePath, $evidencePath)) {
    if (Test-Path -LiteralPath $destination) { Stop-Pilot "destination already exists, refusing to overwrite: $destination" }
}
$profileParent = Split-Path -Parent $profilePath
if ($profileParent) { New-Item -ItemType Directory -Path $profileParent -Force | Out-Null }
New-Item -ItemType Directory -Path $evidencePath -Force | Out-Null

# robocopy 0-7 mean files copied/unchanged; 8 or above is a real failure.
& robocopy.exe $template $profilePath /E /COPY:DAT /R:0 /W:0 /NFL /NDL /NJH /NJS /NP | Out-Null
if ($LASTEXITCODE -ge 8) { Stop-Pilot "robocopy of the profile template failed with code $LASTEXITCODE" }
# robocopy reports success as 1 (files copied); a CI shell exits with the last
# native exit code, so clear it once it has been judged.
$global:LASTEXITCODE = 0
if (-not (Test-Path -LiteralPath $profilePath -PathType Container)) { Stop-Pilot 'the template copy did not create the profile' }

$stdoutPath = Join-Path $evidencePath 'stdout.log'
$stderrPath = Join-Path $evidencePath 'stderr.log'
$profileLogs = Join-Path $profilePath 'logs'
$evidenceLogs = Join-Path $evidencePath 'logs'
$samplesPath = Join-Path $evidencePath 'samples.csv'
$argv = @(('--data-root="{0}"' -f $profilePath), '--no-activation-registration', '--log-level=debug',
    '--exit-after-seconds=395')
$launch = @{ FilePath = $exe; ArgumentList = $argv; WorkingDirectory = (Split-Path -Parent $exe)
    RedirectStandardOutput = $stdoutPath; RedirectStandardError = $stderrPath; PassThru = $true }

$proc = $null
$samples = [Collections.Generic.List[object]]::new()
$writer = [IO.StreamWriter]::new($samplesPath, $false, [Text.UTF8Encoding]::new($false))
$writer.AutoFlush = $true # a killed run keeps every sample it took
$writer.WriteLine('elapsed_ms,ws,private,peak_ws,peak_private,cpu_seconds')
$timer = [Diagnostics.Stopwatch]::StartNew()
$durationMs = 0
try {
    $proc = Start-Process @launch
    while ($true) {
        if ($proc.HasExited) { break }
        try {
            $proc.Refresh()
            $ws = [int64]$proc.WorkingSet64
            $private = [int64]$proc.PrivateMemorySize64
            $peakWs = [int64]$proc.PeakWorkingSet64
            # PeakPagedMemorySize64 is the kernel's peak pagefile usage, the
            # peak private commit the acceptance run compares.
            $peakPrivate = [int64]$proc.PeakPagedMemorySize64
            $cpu = [double]$proc.TotalProcessorTime.TotalSeconds
        } catch {
            break # the process ended between HasExited and the reads
        }
        $elapsed = $timer.ElapsedMilliseconds
        $samples.Add([pscustomobject]@{ elapsed_ms = $elapsed; ws = $ws; private = $private
            peak_ws = $peakWs; peak_private = $peakPrivate; cpu_seconds = $cpu })
        $writer.WriteLine(('{0},{1},{2},{3},{4},{5:F3}' -f $elapsed, $ws, $private, $peakWs, $peakPrivate, $cpu))
        if ($proc.WaitForExit(200)) { break }
        if ($timer.ElapsedMilliseconds -ge 445000) { Stop-Pilot 'process still running at 445 s; the 395 s run did not end' }
    }
    $durationMs = $timer.ElapsedMilliseconds
    if ($durationMs -lt 380000) { Stop-Pilot "process exited after $durationMs ms, before the 380 s floor" }
    if ($durationMs -gt 445000) { Stop-Pilot "process exited after $durationMs ms, past the 445 s ceiling" }
    [void]$proc.WaitForExit(5000)
    if ($proc.ExitCode -ne 0) { Stop-Pilot "process exited with code $($proc.ExitCode); see $stderrPath" }
} finally {
    $writer.Dispose()
    if ($null -ne $proc -and -not $proc.HasExited) { & taskkill.exe /PID $proc.Id /T /F | Out-Null; $global:LASTEXITCODE = 0 }
    Copy-Logs -Source $profileLogs -Destination $evidenceLogs -Process $proc
}

$activeLog = Join-Path $evidenceLogs 'gormlin.log.jsonl'
if (-not (Test-Path -LiteralPath $activeLog)) { Stop-Pilot 'the profile never opened gormlin.log.jsonl; no receipts were retained' }
$interesting = '"msg":"(?:ram\.|boot receipt|boot background|shutdown receipt|agent\.presence\.assignment|conversation: worker roster read|usage: summary read|usage: month replayed|jobs active set|jobs archive months read|archived job ids listed)'
$records = [Collections.Generic.List[object]]::new()
$segments = @(Get-ChildItem -LiteralPath $evidenceLogs -Filter 'gormlin.log.jsonl.segment-*.gz' -File |
    Sort-Object { [int64]([regex]::Match($_.Name, 'segment-(\d+)-').Groups[1].Value) })
foreach ($segment in $segments) {
    Add-LogFile -Path $segment.FullName -Compressed $true -Into $records -Interesting $interesting
}
Add-LogFile -Path $activeLog -Compressed $false -Into $records -Interesting $interesting

$homes = @($records | Where-Object { $_.msg -eq 'boot receipt' -and (Get-Field $_ 'stage') -eq 'homes-open' })
if ($homes.Count -ne 1) { Stop-Pilot "expected one homes-open boot receipt, saw $($homes.Count)" }
$receiptRoot = [string](Get-Field $homes[0] 'data_root')
if ((ConvertTo-NormalPath $receiptRoot) -ne (ConvertTo-NormalPath $profilePath)) {
    Stop-Pilot "profile path receipt names '$receiptRoot', not '$profilePath'"
}
$runComplete = @($records | Where-Object {
    $_.msg -eq 'boot receipt' -and (Get-Field $_ 'stage') -eq 'run-complete' -and (Get-Field $_ 'reason') -eq 'exit-after-seconds'
})
if ($runComplete.Count -lt 1) { Stop-Pilot 'no run-complete exit-after-seconds receipt' }
$exitReceipt = @($records | Where-Object {
    $_.msg -eq 'shutdown receipt' -and (Get-Field $_ 'stage') -eq 'exit' -and [int](Get-Field $_ 'code') -eq 0
})
if ($exitReceipt.Count -lt 1) { Stop-Pilot 'no shutdown receipt with exit code 0' }
$backgroundFailed = @($records | Where-Object { $_.msg -eq 'boot background stage failed' })
if ($backgroundFailed.Count -gt 0) {
    Stop-Pilot ("boot background load failed: stage {0}: {1}" -f (Get-Field $backgroundFailed[0] 'stage'), (Get-Field $backgroundFailed[0] 'cause'))
}

$ramStart = @($records | Where-Object { $_.msg -eq 'ram.start' })
$ramDone = @($records | Where-Object { $_.msg -eq 'ram.done' })
$ramFailed = @($records | Where-Object { $_.msg -eq 'ram.failed' })
$lanes = @($records | Where-Object { $_.msg -eq 'ram.lane' })
$ramSamples = @($records | Where-Object { $_.msg -eq 'ram.sample' })
$rosterReads = @($records | Where-Object { $_.msg -eq 'conversation: worker roster read' })
$summaryReads = @($records | Where-Object { $_.msg -eq 'usage: summary read' })

Write-Host ("run: {0:N0} ms wall, exit {1}, {2} process samples" -f $durationMs, $proc.ExitCode, $samples.Count)
Write-Host ("profile path receipt: {0}" -f $receiptRoot)
Show-Window 'first minute' 0 60000 $samples
Show-Window 'working' 120000 220000 $samples
Show-Window 'settled' 340000 380000 $samples
$peakWs = ($samples | Measure-Object -Property peak_ws -Maximum).Maximum
$peakPrivate = ($samples | Measure-Object -Property peak_private -Maximum).Maximum
Write-Host ("kernel high water: peak ws {0:N0} B, peak private commit {1:N0} B" -f $peakWs, $peakPrivate)

if ($ramStart.Count -gt 0) { Write-Host ("ram.start " + (Show-Fields $ramStart[0] @('ui.lanes', 'ui.deadline_ms'))) }
foreach ($lane in $lanes) {
    Write-Host ("ram.lane " + (Show-Fields $lane @('ui.name', 'ui.count', 'ui.max_ms', 'ui.p95_ms', 'ui.elapsed_ms')))
}
if ($ramDone.Count -gt 0) { Write-Host ("ram.done " + (Show-Fields $ramDone[0] @('ui.elapsed_ms', 'ui.lanes', 'ui.lanes_ok'))) }
foreach ($failure in $ramFailed) {
    Write-Host ("ram.failed " + (Show-Fields $failure @('ui.stage', 'ui.lanes_failed', 'cause')))
}
Write-Host ("roster reads logged: {0}; usage summary reads logged: {1}" -f $rosterReads.Count, $summaryReads.Count)
foreach ($read in @($rosterReads | Select-Object -First 2) + @($rosterReads | Select-Object -Last 1)) {
    Write-Host ("  roster read " + (Show-Fields $read @('outcome', 'rows', 'job_files_known', 'job_files_read', 'child_bodies_decoded', 'inventory_source', 'assignments_ms', 'inventory_ms', 'elapsed_ms')))
}
Write-Host ("ram.sample count {0}" -f $ramSamples.Count)
if ($ramSamples.Count -gt 0) {
    foreach ($sample in @($ramSamples[0], $ramSamples[-1])) {
        Write-Host ("ram.sample " + (Show-Fields $sample @('live', 'heap', 'unused', 'free', 'released', 'total', 'allocs', 'cycles', 'gc_cpu')))
    }
}
$assignments = @($records | Where-Object { $_.msg -like 'agent.presence.assignment_*' })
Write-Host ("assignments: {0} receipt(s)" -f $assignments.Count)
foreach ($assignment in @($assignments | Select-Object -Last 3)) {
    Write-Host ("  {0} {1}" -f $assignment.msg, (Show-Fields $assignment @('standing_agent_id', 'cause')))
}
foreach ($load in @($records | Where-Object { $_.msg -eq 'boot background loads started' })) {
    Write-Host ("index load started: " + (Show-Fields $load @('elapsed_ms_since_process_start')))
}
foreach ($stage in @('jobs-index-background', 'child-origins-background')) {
    $done = @($records | Where-Object { $_.msg -eq 'boot background stage done' -and (Get-Field $_ 'stage') -eq $stage })
    if ($done.Count -eq 0) { Write-Host ("{0}: no completion receipt" -f $stage); continue }
    Write-Host ("{0}: {1}" -f $stage, (Show-Fields $done[0] @('elapsed_ms', 'elapsed_ms_since_process_start', 'ok')))
}
foreach ($usage in @($records | Where-Object { $_.msg -eq 'boot receipt' -and (Get-Field $_ 'stage') -eq 'usage-authority' })) {
    Write-Host ("usage load: " + (Show-Fields $usage @('configuration_revision')))
}
$errors = @($records | Where-Object { $_.level -eq 'WARN' -or $_.level -eq 'ERROR' })
Write-Host ("warn/error receipts: {0}" -f $errors.Count)
foreach ($errorRecord in @($errors | Select-Object -First 10)) {
    Write-Host ("  [{0}] {1} {2}" -f $errorRecord.level, $errorRecord.msg, (Show-Fields $errorRecord @('stage', 'cause', 'effect')))
}
Write-Host ("evidence: {0}" -f $evidencePath)

if ($ramStart.Count -ne 1) { Stop-Pilot "expected exactly one ram.start receipt, saw $($ramStart.Count)" }
if ($ramDone.Count -ne 1) { Stop-Pilot "expected exactly one ram.done receipt, saw $($ramDone.Count)" }
if ($ramFailed.Count -ne 0) { Stop-Pilot "ram.failed was reported: $(Get-Field $ramFailed[0] 'cause')" }
# ram.done is only a pass when it says every lane passed: a lost ram.failed
# receipt must not turn a failed run green.
if ([string](Get-Field $ramDone[0] 'ui.lanes') -ne '5' -or [string](Get-Field $ramDone[0] 'ui.lanes_ok') -ne '5') {
    Stop-Pilot "ram.done did not report five passing lanes: lanes=$(Get-Field $ramDone[0] 'ui.lanes') lanes_ok=$(Get-Field $ramDone[0] 'ui.lanes_ok')"
}
# --log-level=debug must have reached the module debug lines the scans write.
if ($rosterReads.Count -lt 20) { Stop-Pilot "only $($rosterReads.Count) worker roster read receipts; debug logging did not take effect or the roster lane did not run" }
if ($lanes.Count -ne 5) { Stop-Pilot "expected five ram.lane receipts (jobs, usage, roster, refusal, observation), saw $($lanes.Count)" }
$expectedLanes = @{ jobs = 120; usage = 120; roster = 20; refusal = 2; observation = 6 }
$seenLanes = @{}
foreach ($lane in $lanes) {
    $name = [string](Get-Field $lane 'ui.name')
    if ($seenLanes.ContainsKey($name)) { Stop-Pilot "duplicate ram.lane '$name'" }
    $seenLanes[$name] = [int](Get-Field $lane 'ui.count')
}
foreach ($expected in $expectedLanes.GetEnumerator()) {
    if (-not $seenLanes.ContainsKey($expected.Key)) { Stop-Pilot "missing ram.lane '$($expected.Key)'" }
    if ($seenLanes[$expected.Key] -ne $expected.Value) {
        Stop-Pilot "ram.lane '$($expected.Key)' count $($seenLanes[$expected.Key]), expected $($expected.Value)"
    }
}
foreach ($name in $seenLanes.Keys) {
    if (-not $expectedLanes.ContainsKey($name)) { Stop-Pilot "unexpected ram.lane name '$name'" }
}
if ($ramSamples.Count -lt 1200) { Stop-Pilot "only $($ramSamples.Count) ram.sample receipts; the sampler did not run long enough" }
if ($ramSamples.Count -gt 1700) { Stop-Pilot "$($ramSamples.Count) ram.sample receipts exceed the 395 s run bound; check for a timer leak" }
foreach ($name in @('live', 'heap', 'unused', 'free', 'released', 'total', 'allocs', 'cycles', 'gc_cpu')) {
    if ($null -eq (Get-Field $ramSamples[0] $name)) { Stop-Pilot "ram.sample is missing the $name field" }
}
