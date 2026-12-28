# One isolated RAM restore launch, gated on server nonces and native renderer proof.
# Runner dot-sources ram-sample.ps1 and ram-restore-evidence.ps1 first.
# Stage 0 by 24 s, quiet 3 s, samples by 38 s, switches by 55 s, exit at 60 s.
# Whole arm including censuses: 85 s. Report only fixed tokens and bounded numbers.

# The whole arm shares one deadline; the phase cutoffs are the callers'.
function Assert-RestoreArmBudget($Clock, [string]$Stage) {
    if ($null -ne $Clock -and $Clock.ElapsedMilliseconds -ge 85000) { throw "restore-arm: stage=$Stage cause=timeout" }
}

# Child-only environment: a null value removes the name (host CEF override).
function Set-RestoreArmEnvironment($StartInfo, [string]$Name, $Value) {
    if ($null -eq $Value) {
        try { [void]$StartInfo.Environment.Remove($Name) } catch { [void]$StartInfo.EnvironmentVariables.Remove($Name) }
    } else {
        try { $StartInfo.Environment[$Name] = $Value } catch { $StartInfo.EnvironmentVariables[$Name] = $Value }
    }
}

# Read only the capped byte count from the opened handle, never to EOF on a
# growing file. A short read, change in size or invalid UTF-8 is not evidence.
function Read-RestoreArmText([string]$Path, [int]$MaxBytes, [string]$Stage) {
    $stream = $null
    try {
        $stream = [IO.FileStream]::new($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, ([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
        $length = $stream.Length
        if ($length -gt $MaxBytes) { throw "restore-arm: stage=$Stage cause=too_large" }
        $buffer = [byte[]]::new([int]$length)
        $stream.ReadExactly($buffer, 0, $buffer.Length)
        if ($stream.Length -ne $length) { throw "restore-arm: stage=$Stage cause=size_changed" }
        return [Text.UTF8Encoding]::new($false, $true).GetString($buffer)
    } catch {
        if ($_.Exception.Message -like 'restore-arm:*') { throw }
        throw "restore-arm: stage=$Stage cause=unreadable"
    } finally { if ($null -ne $stream) { $stream.Dispose() } }
}

# A unique temp file beside the arm directory, then one rename: no reader sees a
# partial signal, and a stray temp file is never evidence.
function Write-RestoreArmSignal([string]$Dir, [string]$TempRoot, [string]$Name, [string]$Value) {
    $temp = Join-Path $TempRoot ('.' + $Name + '.' + [guid]::NewGuid().ToString('N') + '.tmp')
    try {
        [IO.File]::WriteAllText($temp, $Value, [Text.UTF8Encoding]::new($false))
        [IO.File]::Move($temp, (Join-Path $Dir $Name))
    } finally {
        if (Test-Path -LiteralPath $temp -PathType Leaf) { Remove-Item -LiteralPath $temp -Force -ErrorAction SilentlyContinue }
    }
}

# Only the witness's own files decide quiet: a growing app log or CEF cache must
# not hold the samples back; any new GET, ACK, result or layout write must.
function Get-RestoreArmWitnessStamp([string]$Dir) {
    $parts = @()
    $count = 0
    foreach ($entry in [IO.Directory]::EnumerateFileSystemEntries($Dir)) {
        $count = $count + 1
        if ($count -gt 256) { throw 'restore-arm: stage=evidence cause=inventory_limit' }
        $leaf = [IO.Path]::GetFileName($entry)
        if ($leaf -cnotmatch '^(?:(?:get|ack|result|release)-\d+|failure|window-layout\.json)$') { continue }
        $info = [IO.FileInfo]::new($entry)
        if (-not $info.Exists) { throw 'restore-arm: stage=evidence cause=unexpected_entry' }
        $parts += ('{0}|{1}|{2}' -f $leaf, $info.Length, $info.LastWriteTimeUtc.Ticks)
    }
    return (@($parts | Sort-Object) -join ';')
}

# The app's receipts are the only evidence. Active below zero checks the ledger
# alone: the switch stages need no layout rewrite of their own.
function Test-RestoreArmEvidence {
    param([string]$Dir, [string]$Mode, [string]$Base, [datetime]$SeedStamp, [int]$Step, [int]$Active, [string]$Stage)
    try {
        $ok = [bool](Test-RestoreLedger -Dir $Dir -Mode $Mode -Step $Step)
        if ($Active -ge 0) { $ok = $ok -and [bool](Test-RestoreLayout -Dir $Dir -Base $Base -SeedStamp $SeedStamp -Active $Active) }
    } catch { throw ('restore-arm: stage=' + $Stage + ' cause=evidence_invalid') }
    return [bool]$ok
}

# Poll the evidence, bounded by the caller's cutoff. The clock is read again
# after the evidence because a read takes time: a proof that lands after a hard
# cutoff (24 s, 55 s, 84 s) is a timeout, not a pass.
function Wait-RestoreArmEvidence {
    param([string]$Stage, [string]$Dir, [string]$Mode, [string]$Base, [datetime]$SeedStamp,
        [int]$Step, [int]$Active, [double]$Deadline, $Clock, $Proc)
    $query = @{ Dir = $Dir; Mode = $Mode; Base = $Base; SeedStamp = $SeedStamp; Step = $Step; Active = $Active; Stage = $Stage }
    while ($true) {
        if ($null -ne $Proc -and $Proc.HasExited) { throw "restore-arm: stage=$Stage cause=exited" }
        if (Test-Path -LiteralPath (Join-Path $Dir 'failure')) { throw "restore-arm: stage=$Stage cause=go_failure" }
        if ($Clock.Elapsed.TotalSeconds -ge $Deadline) { throw "restore-arm: stage=$Stage cause=timeout" }
        if (Test-RestoreArmEvidence @query) {
            if ($Clock.Elapsed.TotalSeconds -ge $Deadline) { throw "restore-arm: stage=$Stage cause=timeout" }
            return
        }
        Start-Sleep -Milliseconds 250
    }
}

function Get-RestoreArmMedian([int64[]]$Values) {
    $sorted = @($Values | Sort-Object)
    return $sorted[[int][Math]::Floor($sorted.Count / 2)]
}

function Invoke-RestoreArm {
    param([string]$ExePath, [string]$Root, [int]$Port, [int]$Launch, [string]$Mode)
    $armClock = [Diagnostics.Stopwatch]::StartNew()
    $modeText = ([string]$Mode).ToLowerInvariant()
    if ($modeText -cne 'eager' -and $modeText -cne 'deferred') { throw 'restore-arm: stage=arm cause=unknown_mode' }
    if ($Port -lt 1 -or $Port -gt 65535) { throw 'restore-arm: stage=arm cause=port_out_of_range' }
    if ($Launch -lt 1 -or $Launch -gt 4) { throw 'restore-arm: stage=arm cause=launch_out_of_range' }
    # The plan is eager,deferred,deferred,eager for launches 1..4; a mismatch
    # would label a sample with the other arm's mode in the printed pairs.
    $planMode = 'eager'
    if ($Launch -eq 2 -or $Launch -eq 3) { $planMode = 'deferred' }
    if ($modeText -cne $planMode) { throw 'restore-arm: stage=arm cause=mode_plan' }
    foreach ($needed in @('Measure-RamTree', 'Get-RamPackageCensus', 'Get-RamLateDescendants', 'Test-RestoreLedger', 'Test-RestoreLayout')) {
        if (-not (Get-Command -Name $needed -CommandType Function -ErrorAction SilentlyContinue)) {
            throw 'restore-arm: stage=package cause=interfaces_not_loaded'
        }
    }
    $exe = [IO.Path]::GetFullPath($ExePath)
    if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'restore-arm: stage=package cause=missing_exe' }
    $rootDir = [IO.Path]::GetFullPath($Root)
    if (-not (Test-Path -LiteralPath $rootDir -PathType Container)) { throw 'restore-arm: stage=package cause=missing_root' }

    $base = 'http://127.0.0.1:{0}/p/{1}' -f $Port, $Launch
    $armDir = Join-Path $rootDir ("arm-$Launch")
    if (Test-Path -LiteralPath $armDir) { throw 'restore-arm: stage=package cause=arm_dir_exists' }
    New-Item -ItemType Directory -Path $armDir | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $armDir 'logs') | Out-Null

    # Seed: seven real pages in tab order, tab-1 selected, layout backdated so
    # the app's own rewrite is what the evidence checks.
    $tabs = @()
    foreach ($n in 0..6) { $tabs += [ordered]@{ id = "tab-$n"; url = "$base/$n"; title = "tab $n" } }
    $layout = [ordered]@{ version = 1; width = 1100; height = 700; tabs = $tabs; active_tab_id = 'tab-1' }
    $utf8 = [Text.UTF8Encoding]::new($false)
    [IO.File]::WriteAllText((Join-Path $armDir 'gormlin.json'), '{"Onboarding":"skipped"}', $utf8)
    $layoutPath = Join-Path $armDir 'window-layout.json'
    [IO.File]::WriteAllText($layoutPath, (ConvertTo-Json -InputObject $layout -Depth 6 -Compress), $utf8)
    [IO.File]::SetLastWriteTimeUtc($layoutPath, [datetime]::UtcNow.AddMinutes(-1))
    $seedStamp = (Get-Item -LiteralPath $layoutPath).LastWriteTimeUtc

    $psi = [Diagnostics.ProcessStartInfo]::new()
    $psi.FileName = $exe
    $psi.WorkingDirectory = Split-Path -Parent $exe
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    foreach ($arg in @("--data-root=$armDir", '--autorun-stage=browser', '--no-activation-registration', '--log-level=info', '--debug=browser', '--exit-after-seconds=60')) {
        [void]$psi.ArgumentList.Add($arg)
    }
    Set-RestoreArmEnvironment $psi 'GORMLIN_CEF_DIR' $null
    Set-RestoreArmEnvironment $psi 'GORMLIN_RAM_DIR' $armDir
    Set-RestoreArmEnvironment $psi 'GORMLIN_RAM_BASE' $base
    Set-RestoreArmEnvironment $psi 'GORMLIN_RAM_MODE' $modeText

    $proc = [Diagnostics.Process]::new()
    $proc.StartInfo = $psi
    $started = 0
    try {
        $budget = [Math]::Floor(85 - $armClock.Elapsed.TotalSeconds)
        if ($budget -lt 1) { throw 'restore-arm: stage=prelaunch cause=timeout' }
        $null = Get-RamPackageCensus -ExePath $exe -TimeoutSeconds ([Math]::Min(8, [int]$budget)) -Stage prelaunch
        Assert-RestoreArmBudget $armClock prelaunch
        $clock = [Diagnostics.Stopwatch]::StartNew()
        if (-not $proc.Start()) { throw 'restore-arm: stage=launch cause=start_failed' }
        $started = $proc.Id
        # Async drains keep both pipes clear; their text is never printed.
        [void]$proc.StandardOutput.BaseStream.CopyToAsync([IO.Stream]::Null)
        [void]$proc.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)
        $evidence = @{ Dir = $armDir; Mode = $modeText; Base = $base; SeedStamp = $seedStamp }

        # Stage 0 is spontaneous: by 24 s the ledger holds the eager set (or the
        # deferred selected tab alone) and the rewrite still selects tab-1.
        Wait-RestoreArmEvidence @evidence -Stage stage0 -Step 0 -Active 1 -Deadline 24 -Clock $clock -Proc $proc

        # Quiet for 3 s: no new GET, ACK, result or layout write; a 3 s interval ending at or after 32 s is late, not quiet.
        $stamp = $null
        $stableSince = 0.0
        $quiet = $false
        while ($clock.Elapsed.TotalSeconds -lt 32) {
            if ($proc.HasExited) { throw ('restore-arm: stage=quiet cause=exited code=' + $proc.ExitCode) }
            if (Test-Path -LiteralPath (Join-Path $armDir 'failure')) { throw 'restore-arm: stage=quiet cause=go_failure' }
            if (-not (Test-RestoreArmEvidence @evidence -Step 0 -Active 1 -Stage quiet)) { $stamp = $null }
            else {
                $now = Get-RestoreArmWitnessStamp $armDir
                $at = $clock.Elapsed.TotalSeconds
                if ($at -ge 32) { break }
                if ($stamp -cne $now) { $stamp = $now; $stableSince = $at }
                elseif (($at - $stableSince) -ge 3) { $quiet = $true; break }
            }
            Start-Sleep -Milliseconds 250
        }
        if (-not $quiet) { throw 'restore-arm: stage=quiet cause=never_quiet' }

        # Three samples a second apart, one tree, stage 0 proven around each read.
        [int]$pinnedQuerySeconds = $script:RamSampleQuerySeconds
        $samples = @()
        for ($index = 0; $index -lt 3; $index++) {
            if ($index -gt 0) { Start-Sleep -Seconds 1 }
            if ($proc.HasExited) { throw 'restore-arm: stage=measure cause=exited' }
            # Split the remaining time across three serial CIM queries; timeouts are best effort.
            if ($clock.Elapsed.TotalSeconds -ge 35) { throw 'restore-arm: stage=measure cause=sample_deadline' }
            $proven = [bool](Test-RestoreArmEvidence @evidence -Step 0 -Active 1 -Stage measure)
            [int]$querySeconds = [Math]::Min($pinnedQuerySeconds, [int][Math]::Floor((38.0 - $clock.Elapsed.TotalSeconds) / 3.0))
            if ($querySeconds -lt 1 -or $clock.Elapsed.TotalSeconds -ge 35) { throw 'restore-arm: stage=measure cause=sample_deadline' }
            if (-not $proven) { throw 'restore-arm: stage=measure cause=evidence_changed' }
            try {
                $script:RamSampleQuerySeconds = $querySeconds
                $reading = Measure-RamTree -RootId $started
            } catch {
                $site = $_.InvocationInfo
                $line = 'unknown'
                if ($site.ScriptName -eq (Join-Path $PSScriptRoot 'ram-sample.ps1') -and $site.ScriptLineNumber -in 1..242) { $line = $site.ScriptLineNumber }
                throw "restore-arm: stage=measure cause=sample_failed sample=$($index + 1) sampler_line=$line"
            } finally { $script:RamSampleQuerySeconds = $pinnedQuerySeconds }
            if ($proc.HasExited) { throw 'restore-arm: stage=measure cause=exited' }
            if ($clock.Elapsed.TotalSeconds -ge 38) { throw 'restore-arm: stage=measure cause=sample_deadline' }
            $proven = [bool](Test-RestoreArmEvidence @evidence -Step 0 -Active 1 -Stage measure)
            if ($clock.Elapsed.TotalSeconds -ge 38) { throw 'restore-arm: stage=measure cause=sample_deadline' }
            if (-not $proven) { throw 'restore-arm: stage=measure cause=evidence_changed' }
            $samples += $reading
        }
        foreach ($sample in $samples) {
            if ($null -eq $sample -or [int64]$sample.Renderers -lt 1 -or [int64]$sample.Working -le 0 -or [int64]$sample.Commit -le 0) {
                throw 'restore-arm: stage=measure cause=incomplete_sample'
            }
        }
        $signatures = @($samples | ForEach-Object {
                (@($_.Members | ForEach-Object { '{0}:{1}' -f $_.Id, ([DateTimeOffset]$_.Created).ToString('o') }) | Sort-Object) -join ';'
            })
        if ((@($signatures | Sort-Object -Unique)).Count -ne 1) { throw 'restore-arm: stage=members cause=unstable' }
        $members = @($samples[2].Members)
        $median = [pscustomobject]@{
            Working   = (Get-RestoreArmMedian -Values @($samples | ForEach-Object { [int64]$_.Working }))
            Commit    = (Get-RestoreArmMedian -Values @($samples | ForEach-Object { [int64]$_.Commit }))
            Renderers = (Get-RestoreArmMedian -Values @($samples | ForEach-Object { [int64]$_.Renderers }))
        }

        # Release 1..3 in order; each stage's ledger is proven before the next
        # signal, and the Go witness publishes result-S only after its proof.
        for ($stage = 1; $stage -le 3; $stage++) {
            $tag = "switch-$stage"
            if ($proc.HasExited) { throw ('restore-arm: stage=' + $tag + ' cause=exited code=' + $proc.ExitCode) }
            if (Test-Path -LiteralPath (Join-Path $armDir 'failure')) { throw ('restore-arm: stage=' + $tag + ' cause=go_failure') }
            if ($clock.Elapsed.TotalSeconds -ge 55) { throw ('restore-arm: stage=' + $tag + ' cause=timeout') }
            Write-RestoreArmSignal -Dir $armDir -TempRoot $rootDir -Name "release-$stage" -Value '1'
            Wait-RestoreArmEvidence @evidence -Stage $tag -Step $stage -Active (-1) -Deadline 55 -Clock $clock -Proc $proc
        }

        # The app exits itself at 60 s; shutdown room runs to 72 s.
        $remainingMs = 72000 - $armClock.ElapsedMilliseconds
        if ($remainingMs -lt 1000) { throw 'restore-arm: stage=exit cause=timeout' }
        if (-not $proc.WaitForExit([int]$remainingMs)) { throw 'restore-arm: stage=exit cause=timeout' }
        Assert-RestoreArmBudget $armClock exit
        $exitCode = [int]$proc.ExitCode
        if ($exitCode -ne 0) { throw ('restore-arm: stage=exit cause=nonzero code=' + $exitCode) }
        try { $rootExited = [datetime]$proc.ExitTime } catch { throw 'restore-arm: stage=exit cause=exit_time_unreadable' }
        Assert-RestoreArmBudget $armClock exit

        # Clean shutdown, proven by the app's own exit receipt for this pid.
        $markerPath = Join-Path (Join-Path $armDir 'logs') 'last-exit.json'
        if (-not (Test-Path -LiteralPath $markerPath -PathType Leaf)) { throw 'restore-arm: stage=marker cause=missing' }
        $markerText = Read-RestoreArmText -Path $markerPath -MaxBytes 65536 -Stage marker
        try { $marker = $markerText | ConvertFrom-Json -ErrorAction Stop } catch { throw 'restore-arm: stage=marker cause=malformed' }
        if ([string]$marker.state -cne 'clean') { throw 'restore-arm: stage=marker cause=not_clean' }
        if ([string]$marker.ended_by -cne 'shutdown') { throw 'restore-arm: stage=marker cause=not_shutdown' }
        if ([int]$marker.pid -ne $started) { throw 'restore-arm: stage=marker cause=pid_mismatch' }
        Assert-RestoreArmBudget $armClock marker

        # Shutdown persists the last selection: stage 3 (tab-0) is active.
        Wait-RestoreArmEvidence @evidence -Stage final -Step 3 -Active 0 -Deadline 84 -Clock $armClock -Proc $null
        Assert-RestoreArmBudget $armClock final

        # Nothing of the packaged image may outlive the launch, by identity.
        $budget = [Math]::Floor(85 - $armClock.Elapsed.TotalSeconds)
        if ($budget -lt 1) { throw 'restore-arm: stage=descendants cause=timeout' }
        $censusArgs = @{ RootId = $started; Exited = $rootExited; Members = $members; ExePath = $exe; TimeoutSeconds = [Math]::Min(8, [int]$budget) }
        $left = @(Get-RamLateDescendants @censusArgs)
        Assert-RestoreArmBudget $armClock descendants
        if ($left.Count -gt 0) { throw 'restore-arm: stage=descendants cause=leftover' }
    } catch {
        # A raw .NET message would carry a path; keep the report to stage tokens.
        $message = [string]$_.Exception.Message
        if ($message -like 'restore-arm:*' -or $message -like 'ram-arm:*') { throw }
        throw 'restore-arm: stage=arm cause=unexpected_failure'
    } finally {
        $survived = $false
        try {
            if ($started -gt 0 -and -not $proc.HasExited) {
                # Retained launch handle only. Never target a PID or follow a parent link to kill.
                $proc.Kill()
                $waitMs = [int][Math]::Clamp((85000L - $armClock.ElapsedMilliseconds), 0L, 10000L)
                $survived = -not $proc.WaitForExit($waitMs)
            }
        } catch { $survived = $true } finally { $proc.Dispose() }
        if ($survived) { throw 'restore-arm: stage=cleanup cause=app_stop_failed' }
    }
    if ($armClock.Elapsed.TotalSeconds -ge 85) { throw 'restore-arm: stage=final cause=timeout' }
    return $median
}
