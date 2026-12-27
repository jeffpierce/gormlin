# Arm C: one package launch over one arm's saved tabs, gated on the app's own
# receipts, then sampled. Dot-source tools/windows/ram-sample.ps1 first:
# Measure-RamTree (B) owns the tree census and counters, this file owns the
# launch, the gates and the three samples; ram-arm-evidence.ps1 (sibling, loaded
# below) owns the evidence readers. Nothing here prints logs, paths, URLs or app
# error text; a failure names a stage and a cause token.
#
# Launch gates by 22 s, quiet by 32 s, samples begun before 35 s and done by
# 38 s (the app exits itself at 40 s). Whole arm including exit census: 60 s.

. (Join-Path $PSScriptRoot 'ram-arm-evidence.ps1')

function Invoke-RamArm {
    param([string]$ExePath, [string]$Root, [int]$Port, [int]$Launch, [string]$Arm)

    $armClock = [Diagnostics.Stopwatch]::StartNew()
    $Arm = $Arm.ToUpperInvariant()
    if ($Arm -notin @('A', 'B', 'C')) { throw 'ram-arm: stage=arm cause=unknown' }
    if ($Port -lt 1 -or $Port -gt 65535) { throw 'ram-arm: stage=port cause=out_of_range' }
    $exe = [IO.Path]::GetFullPath($ExePath)
    if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'ram-arm: stage=package cause=missing_exe' }
    foreach ($needed in @('Measure-RamTree', 'Get-RamPackageCensus', 'Get-RamLateDescendants')) {
        if (-not (Get-Command -Name $needed -CommandType Function -ErrorAction SilentlyContinue)) {
            throw 'ram-arm: stage=package cause=ram_sample_not_dot_sourced'
        }
    }
    $rootDir = [IO.Path]::GetFullPath($Root)
    if (-not (Test-Path -LiteralPath $rootDir -PathType Container)) { throw 'ram-arm: stage=package cause=missing_root' }

    $plan = Get-RamArmPlan -Port $Port -Launch $Launch -Arm $Arm
    $armDir = Join-Path $rootDir "arm-$Launch"
    New-Item -ItemType Directory -Path $armDir | Out-Null
    $logsDir = Join-Path $armDir 'logs'
    New-Item -ItemType Directory -Path $logsDir | Out-Null

    $utf8 = [Text.UTF8Encoding]::new($false)
    [IO.File]::WriteAllText((Join-Path $armDir 'gormlin.json'), '{"Onboarding":"skipped"}', $utf8)
    $layoutPath = Join-Path $armDir 'window-layout.json'
    [IO.File]::WriteAllText($layoutPath, (ConvertTo-Json -InputObject $plan.Layout -Depth 6 -Compress), $utf8)
    [IO.File]::SetLastWriteTimeUtc($layoutPath, [datetime]::UtcNow.AddMinutes(-1))
    $seedStamp = (Get-Item -LiteralPath $layoutPath).LastWriteTimeUtc
    $ackPath = Join-Path $rootDir "acks-$Launch.txt"
    $logPath = Join-Path $logsDir 'gormlin.log.jsonl'
    $markerPath = Join-Path $logsDir 'last-exit.json'

    $psi = [Diagnostics.ProcessStartInfo]::new()
    $psi.FileName = $exe
    $psi.WorkingDirectory = Split-Path -Parent $exe # the package's own directory
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    foreach ($arg in @("--data-root=$armDir", '--autorun-stage=browser', '--no-activation-registration',
            '--log-level=info', '--debug=browser', '--exit-after-seconds=40')) {
        [void]$psi.ArgumentList.Add($arg)
    }
    # Clear the override for this child only: the arm must load the extracted package.
    try { [void]$psi.Environment.Remove('GORMLIN_CEF_DIR') } catch { [void]$psi.EnvironmentVariables.Remove('GORMLIN_CEF_DIR') }

    $proc = [Diagnostics.Process]::new()
    $proc.StartInfo = $psi
    $started = 0
    try {
        $budget = [Math]::Floor(60 - $armClock.Elapsed.TotalSeconds)
        if ($budget -lt 1) { throw 'ram-arm: stage=prelaunch cause=timeout' }
        $null = Get-RamPackageCensus -ExePath $exe -TimeoutSeconds ([Math]::Min(8, [int]$budget)) -Stage prelaunch
        Assert-RamArmBudget $armClock prelaunch
        $clock = [Diagnostics.Stopwatch]::StartNew()
        if (-not $proc.Start()) { throw 'ram-arm: stage=arm cause=launch_failed' }
        $started = $proc.Id
        # Async drains keep both pipes clear; their text is never printed.
        [void]$proc.StandardOutput.BaseStream.CopyToAsync([IO.Stream]::Null)
        [void]$proc.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)

        # Ready cutoff: every gate, layout included, observed within 22 s of the launch.
        $rows = [Collections.ArrayList]::new()
        $observed = [Text.StringBuilder]::new()
        $logOffset = [int64]0
        $gate = [pscustomobject]@{ Ready = $false; Missing = @('not_observed') }
        $gateAt = 0.0
        while ($clock.Elapsed.TotalSeconds -lt 22) {
            if ($proc.HasExited) { throw ('ram-arm: stage=gates cause=exited code=' + $proc.ExitCode) }
            Add-RamArmRows -Rows $rows -Observed $observed -Text (Read-RamArmLogTail -Path $logPath -Offset ([ref]$logOffset))
            $gate = Measure-RamArmGate -Rows $rows -Acks @(Read-RamArmAcks -Path $ackPath) -Plan $plan -LayoutPath $layoutPath -SeedStamp $seedStamp
            $gateAt = $clock.Elapsed.TotalSeconds
            if ($gate.Ready -or $gateAt -ge 22) { break }
            Start-Sleep -Milliseconds 250
        }
        if (-not $gate.Ready) { throw ('ram-arm: stage=gates cause=' + ($gate.Missing -join '_')) }
        if ($gateAt -ge 22) { throw 'ram-arm: stage=gates cause=ready_after_cutoff' }

        # Pin the first successful gate to the exact prefix seen live. A delayed
        # record after that prefix is in scope even if stamped before ready.
        $readyCount = $rows.Count
        $readyUtc = [datetime]::UtcNow

        # Quiet for 3 s: no new ACK and no new browser readiness/visibility row.
        # Unrelated log traffic does not count.
        $quietSince = $clock.Elapsed.TotalSeconds; $lastMark = ''; $quiet = $false
        while ($clock.Elapsed.TotalSeconds -lt 32) {
            if ($proc.HasExited) { throw ('ram-arm: stage=quiescence cause=exited code=' + $proc.ExitCode) }
            Assert-RamArmVisible -Rows $rows -Observed $observed -Path $logPath -Offset ([ref]$logOffset) -Stage quiescence
            $mark = Get-RamArmQuietMark -Rows $rows -AckCount (@(Read-RamArmAcks -Path $ackPath)).Count
            $now = $clock.Elapsed.TotalSeconds
            if ($now -ge 32) { break }
            if ($mark -ne $lastMark) {
                $lastMark = $mark
                $quietSince = $now
            } elseif (($now - $quietSince) -ge 3) {
                $quiet = $true
                break
            }
            Start-Sleep -Milliseconds 250
        }
        if (-not $quiet) { throw 'ram-arm: stage=quiescence cause=never_quiet' }

        $samples = @()
        for ($index = 0; $index -lt 3; $index++) {
            if ($index -gt 0) { Start-Sleep -Seconds 1 }
            Assert-RamArmVisible -Rows $rows -Observed $observed -Path $logPath -Offset ([ref]$logOffset) -Stage measure
            if ($proc.HasExited) { throw 'ram-arm: stage=measure cause=exited' }
            if ($clock.Elapsed.TotalSeconds -ge 35) { throw 'ram-arm: stage=measure cause=sample_deadline' }
            try { $reading = Measure-RamTree -RootId $started } catch { throw 'ram-arm: stage=measure cause=sample_failed' }
            Assert-RamArmVisible -Rows $rows -Observed $observed -Path $logPath -Offset ([ref]$logOffset) -Stage measure
            if ($proc.HasExited) { throw 'ram-arm: stage=measure cause=exited' }
            if ($clock.Elapsed.TotalSeconds -ge 38) { throw 'ram-arm: stage=measure cause=sample_deadline' }
            $samples += $reading
        }
        $sampleEndUtc = [datetime]::UtcNow
        $sampleEndAt = $clock.Elapsed.TotalSeconds
        foreach ($sample in $samples) {
            if ([int64]$sample.Renderers -lt 1 -or [int64]$sample.Working -le 0 -or [int64]$sample.Commit -le 0) {
                throw 'ram-arm: stage=measure cause=incomplete_sample'
            }
        }
        # Same member identities in all three samples, or the arm is not one tree.
        $signatures = @($samples | ForEach-Object {
                $row = $_
                (@($row.Members | ForEach-Object { '{0}:{1}' -f $_.Id, ([DateTimeOffset]$_.Created).ToString('o') }) | Sort-Object) -join ';'
            })
        if ((@($signatures | Sort-Object -Unique)).Count -ne 1) { throw 'ram-arm: stage=members cause=unstable' }
        $members = @($samples[2].Members)

        $median = [pscustomobject]@{
            Working   = (Get-RamArmMedian -Values @($samples | ForEach-Object { [int64]$_.Working }))
            Commit    = (Get-RamArmMedian -Values @($samples | ForEach-Object { [int64]$_.Commit }))
            Renderers = (Get-RamArmMedian -Values @($samples | ForEach-Object { [int64]$_.Renderers }))
        }

        # The app exits on its own by 60 s from the launch, and it exits clean.
        $remaining = 60000 - $armClock.ElapsedMilliseconds
        if ($remaining -lt 1000 -or -not $proc.WaitForExit([int]$remaining) -or $armClock.Elapsed.TotalSeconds -ge 60) {
            throw 'ram-arm: stage=exit cause=timeout'
        }
        Assert-RamArmBudget $armClock exit
        if ($proc.ExitCode -ne 0) { throw ('ram-arm: stage=exit cause=nonzero code=' + $proc.ExitCode) }
        try { $rootExited = [datetime]$proc.ExitTime } catch { throw 'ram-arm: stage=exit cause=exit_time_unreadable' }
        Assert-RamArmBudget $armClock exit

        # The sink is asynchronous. Replay from zero after exit, not from the
        # last poll. Never let a shutdown hide redefine the sample interval.
        Assert-RamArmBudget $armClock read
        $exitUtc = $rootExited.ToUniversalTime()
        $wallSeconds = ($sampleEndUtc - $readyUtc).TotalSeconds
        if ($sampleEndUtc -ge $exitUtc -or [Math]::Abs($wallSeconds - ($sampleEndAt - $gateAt)) -gt 0.1 -or
            [Math]::Abs(([datetime]::UtcNow - $sampleEndUtc).TotalSeconds - ($clock.Elapsed.TotalSeconds - $sampleEndAt)) -gt 0.1) {
            throw 'ram-arm: stage=final_gates cause=ambiguous_clock'
        }
        $replay = [pscustomobject]@{
            ReadyCount = $readyCount; LiveCount = $rows.Count; ReadyUtc = $readyUtc
            SampleEndUtc = $sampleEndUtc; ExitUtc = $exitUtc; LastUtc = $null
        }
        $rows = [Collections.ArrayList]::new()
        $whole = Read-RamArmFinalLog -Path $logPath -Observed $observed -FinalClock $armClock
        Assert-RamArmBudget $armClock read
        Add-RamArmRows -Rows $rows -Text $whole -Stage final_gates -FinalClock $armClock -Replay $replay
        Assert-RamArmBudget $armClock final_gates
        $finalAcks = @(Read-RamArmAcks -Path $ackPath)
        Assert-RamArmBudget $armClock acks
        $final = Measure-RamArmGate -Rows $rows -Acks $finalAcks -Plan $plan -LayoutPath $layoutPath `
            -SeedStamp $seedStamp -FinalClock $armClock
        Assert-RamArmBudget $armClock final_gates
        if (-not $final.Ready) { throw ('ram-arm: stage=final_gates cause=' + ($final.Missing -join '_')) }

        Assert-RamArmBudget $armClock marker
        if (-not (Test-Path -LiteralPath $markerPath -PathType Leaf)) { throw 'ram-arm: stage=marker cause=missing' }
        $markerText = Read-RamArmText -Path $markerPath -MaxBytes 65536 -Stage marker
        Assert-RamArmBudget $armClock marker
        try { $marker = $markerText | ConvertFrom-Json -ErrorAction Stop } catch { throw 'ram-arm: stage=marker cause=malformed' }
        if ([string]$marker.state -cne 'clean') { throw 'ram-arm: stage=marker cause=not_clean' }
        if ([string]$marker.ended_by -cne 'shutdown') { throw 'ram-arm: stage=marker cause=not_shutdown' }
        if ([int]$marker.pid -ne $started) { throw 'ram-arm: stage=marker cause=pid_mismatch' }

        Assert-RamArmBudget $armClock marker

        # Scope: sampled identities, their direct children in the exit census,
        # and any survivor of the packaged image regardless of ancestry.
        Assert-RamArmBudget $armClock descendants
        $budget = [Math]::Floor(60 - $armClock.Elapsed.TotalSeconds)
        if ($budget -lt 1) { throw 'ram-arm: stage=final_gates cause=timeout' }
        $left = @(Get-RamLateDescendants -RootId $started -Exited $rootExited -Members $members -ExePath $exe `
            -TimeoutSeconds ([Math]::Min(8, [int]$budget)))
        Assert-RamArmBudget $armClock descendants
        if ($left.Count -gt 0) { throw 'ram-arm: stage=descendants cause=leftover' }
    } catch {
        # A raw .NET message would carry a path; keep the report to stage tokens.
        if (([string]$_.Exception.Message) -like 'ram-arm:*') { throw }
        throw 'ram-arm: stage=arm cause=unexpected_failure'
    } finally {
        $survived = $false
        try {
            if ($started -gt 0 -and -not $proc.HasExited) {
                # Retained launch handle only. Never target a PID or follow a parent link to kill.
                $proc.Kill()
                $waitMs = [int][Math]::Clamp((60000L - $armClock.ElapsedMilliseconds), 0L, 10000L)
                $survived = -not $proc.WaitForExit($waitMs)
            }
        } catch { $survived = $true } finally { $proc.Dispose() }
        if ($survived) { throw 'ram-arm: stage=cleanup cause=app_stop_failed' }
    }
    if ($armClock.Elapsed.TotalSeconds -ge 60) { throw 'ram-arm: stage=final_gates cause=timeout' }
    return $median
}
