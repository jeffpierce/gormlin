# Evidence readers for arm C (ram-arm.ps1 dot-sources this file). Nothing here
# prints logs, paths, URLs or app error text; callers report stage tokens.
#
# Evidence read (never substituted, per the contract):
#   cef.host.start              platform=windows sandbox_enabled startup_complete
#   browser initial navigation  restored true
#   browser tab restore issued  tab_id set exactly the saved remainder
#   browser wiring ready
#   browser native visibility   last readback for tab-0, actual true
#   <root>/acks-<launch>.txt    exactly the ACK digits the arm can produce
#   window-layout.json          rewritten after the seed, exact ids, active tab

# The final gates share one whole-arm deadline; startup has its own cutoffs.
function Assert-RamArmBudget($Clock, [string]$Stage) {
    if ($null -ne $Clock -and $Clock.ElapsedMilliseconds -ge 60000) {
        throw "ram-arm: stage=$Stage cause=timeout"
    }
}

# Read only the capped byte count from the opened handle, never to EOF on a
# growing file. A short read, change in size or invalid UTF-8 is not evidence.
function Read-RamArmText([string]$Path, [int]$MaxBytes, [string]$Stage) {
    $stream = $null
    try {
        $stream = [IO.FileStream]::new($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read,
            ([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
        $length = $stream.Length
        if ($length -gt $MaxBytes) { throw "ram-arm: stage=$Stage cause=too_large" }
        $buffer = [byte[]]::new([int]$length)
        $stream.ReadExactly($buffer, 0, $buffer.Length)
        if ($stream.Length -ne $length) { throw "ram-arm: stage=$Stage cause=size_changed" }
        return [Text.UTF8Encoding]::new($false, $true).GetString($buffer)
    } catch {
        if ($_.Exception.Message -like 'ram-arm:*') { throw }
        throw "ram-arm: stage=$Stage cause=unreadable"
    } finally {
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

# Appended log text only, advanced by whole lines so a half-written tail is
# re-read. The offset is a byte offset; the cap bounds one arm's evidence.
function Read-RamArmLogTail([string]$Path, [ref]$Offset, [switch]$RequireComplete) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        if ($RequireComplete -or $Offset.Value -gt 0) { throw 'ram-arm: stage=read cause=log_missing' }
        return $null
    }
    $stream = $null
    try {
        $stream = [IO.FileStream]::new($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read,
            ([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
        $length = $stream.Length
        if ($length -gt 67108864) { throw 'ram-arm: stage=read cause=log_too_large' }
        if ($length -lt $Offset.Value) { throw 'ram-arm: stage=read cause=log_truncated' }
        if ($length -le $Offset.Value) { return $null }
        [void]$stream.Seek($Offset.Value, [IO.SeekOrigin]::Begin)
        $buffer = [byte[]]::new([int]($length - $Offset.Value))
        $stream.ReadExactly($buffer, 0, $buffer.Length)
        if ($RequireComplete -and ($buffer[-1] -ne 10 -or $stream.Length -ne $length)) {
            throw 'ram-arm: stage=read cause=partial_tail'
        }
        $end = [Array]::LastIndexOf($buffer, [byte]10)
        if ($end -lt 0) { return $null }
        $Offset.Value = $Offset.Value + $end + 1
        return [Text.UTF8Encoding]::new($false, $true).GetString($buffer, 0, $end + 1)
    } catch [Text.DecoderFallbackException] {
        throw 'ram-arm: stage=read cause=log_encoding'
    } catch [IO.IOException] {
        throw 'ram-arm: stage=read cause=log_unreadable'
    } catch [UnauthorizedAccessException] {
        throw 'ram-arm: stage=read cause=log_denied'
    } finally {
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

function Read-RamArmFinalLog([string]$Path, $Observed, $FinalClock) {
    # diag/file_sink_retention.go: .segment-<start>-<end>.gz, its temporary
    # files and legacy .<number> siblings all invalidate single-file evidence.
    $prefix = [IO.Path]::GetFileName($Path) + '.'
    $count = 0
    foreach ($entry in [IO.Directory]::EnumerateFileSystemEntries([IO.Path]::GetDirectoryName($Path))) {
        Assert-RamArmBudget $FinalClock read
        if (++$count -gt 128) { throw 'ram-arm: stage=read cause=log_inventory_limit' }
        if ([IO.Path]::GetFileName($entry).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
            throw 'ram-arm: stage=read cause=log_rotated'
        }
    }
    Assert-RamArmBudget $FinalClock read
    $offset = [int64]0
    $whole = Read-RamArmLogTail -Path $Path -Offset ([ref]$offset) -RequireComplete
    Assert-RamArmBudget $FinalClock read
    if (-not $whole -or -not $whole.StartsWith($Observed.ToString(), [StringComparison]::Ordinal)) {
        throw 'ram-arm: stage=read cause=log_prefix_changed'
    }
    return $whole
}

# Compare the original zoned slog stamp, not a PowerShell-localized date.
# File order alone cannot separate buffered evidence from a shutdown hide.
function Test-RamArmAfterSample([string]$Line, [int]$Index, $Replay) {
    $doc = $null
    try {
        $doc = [Text.Json.JsonDocument]::Parse($Line, [Text.Json.JsonDocumentOptions]::new())
        $stamp = $doc.RootElement.GetProperty('time')
        if ($stamp.GetString() -cnotmatch '(Z|[+-]\d\d:\d\d)$') { throw 'no_zone' }
        $utc = $stamp.GetDateTimeOffset().UtcDateTime
    } catch { throw 'ram-arm: stage=final_gates cause=visibility_time' }
    finally { if ($null -ne $doc) { $doc.Dispose() } }
    if (($null -ne $Replay.LastUtc -and $utc -lt $Replay.LastUtc) -or $utc -gt $Replay.ExitUtc -or
        ($Index -lt $Replay.ReadyCount -and $utc -gt $Replay.ReadyUtc) -or
        ($Index -lt $Replay.LiveCount -and $utc -gt $Replay.SampleEndUtc)) {
        throw 'ram-arm: stage=final_gates cause=visibility_order'
    }
    $Replay.LastUtc = $utc
    return $utc -gt $Replay.SampleEndUtc
}

function Add-RamArmRows($Rows, [string]$Text, [string]$Stage = 'gates', $FinalClock = $null, $Observed = $null, $Replay = $null) {
    if (-not $Text) { return }
    if ($null -ne $Observed) { [void]$Observed.Append($Text) }
    $index = -1
    foreach ($line in ($Text.Substring(0, $Text.Length - 1) -split "`n")) {
        $index++
        Assert-RamArmBudget $FinalClock $Stage
        $trim = $line.Trim()
        try { $row = $trim | ConvertFrom-Json -ErrorAction Stop } catch { throw 'ram-arm: stage=read cause=malformed_row' }
        if (-not $trim.StartsWith('{') -or $row.msg -isnot [string]) { throw 'ram-arm: stage=read cause=malformed_row' }
        if ($row.msg -cin 'diag.log.rotated', 'diag.log.pruned') { throw 'ram-arm: stage=read cause=log_rotated' }
        if ($row.msg -cin 'diag.file_sink_overflow', 'diag.log.write_recovered', 'diag.log.reopened') {
            throw 'ram-arm: stage=read cause=log_loss'
        }
        if ($row.msg -cin 'browser native visibility readback', 'browser native visibility readback failed') {
            if ($row.tab_id -isnot [string] -or -not $row.tab_id) { throw "ram-arm: stage=$Stage cause=visibility_identity" }
            if ($row.tab_id -ceq 'tab-0') {
                if ($null -ne $Replay -and (Test-RamArmAfterSample $trim $index $Replay)) { continue }
                if ($row.msg -ceq 'browser native visibility readback failed') {
                    throw "ram-arm: stage=$Stage cause=visibility_readback_failed"
                }
                if ($null -ne $Replay -and $index -ge $Replay.ReadyCount -and
                    ($row.actual -isnot [bool] -or -not $row.actual)) {
                    throw 'ram-arm: stage=final_gates cause=visibility_lost'
                }
            }
        }
        [void]$Rows.Add($row)
    }
}

# The gate established actual=true. Check every subsequent readback, not
# just the last in a batch: a hide followed by a show invalidates the arm.
function Assert-RamArmVisible($Rows, [string]$Path, [ref]$Offset, [string]$Stage, $Observed) {
    $first = $Rows.Count
    Add-RamArmRows -Rows $Rows -Observed $Observed -Stage $Stage -Text (Read-RamArmLogTail -Path $Path -Offset $Offset -RequireComplete)
    for ($i = $first; $i -lt $Rows.Count; $i++) {
        $row = $Rows[$i]
        if ($row.msg -ceq 'browser native visibility readback' -and $row.tab_id -ceq 'tab-0' -and
            ($row.actual -isnot [bool] -or -not $row.actual)) {
            throw "ram-arm: stage=$Stage cause=visibility_lost"
        }
    }
}

function Read-RamArmAcks([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { return @() }
    $text = Read-RamArmText -Path $Path -MaxBytes 14 -Stage acks
    if ($text.Length -eq 0) { return @() }
    if ($text -cnotmatch '\A(?:[0-6]\n){1,7}\z') { throw 'ram-arm: stage=acks cause=malformed' }
    return $text.TrimEnd("`n") -split "`n"
}

function Get-RamArmMedian([int64[]]$Values) {
    $sorted = @($Values | Sort-Object)
    return $sorted[[int][Math]::Floor($sorted.Count / 2)]
}

# One arm's seed: A is the sole loaded page, B adds six blank tabs, C adds six
# loaded pages. File order 1,0,2,3,4,5,6 makes tab-1 the initial tab and the
# restored remainder exactly tab-0,2,3,4,5,6, with the selected tab-0 presented.
function Get-RamArmPlan([int]$Port, [int]$Launch, [string]$Arm) {
    $base = 'http://127.0.0.1:{0}/page/{1}' -f $Port, $Launch
    $tabs = @()
    $restore = @()
    if ($Arm -ceq 'A') {
        $tabs += [ordered]@{ id = 'tab-0'; url = "$base/0"; title = 'page 0' }
        $acks = @('0')
    } else {
        foreach ($n in @(1, 0, 2, 3, 4, 5, 6)) {
            $url = 'about:blank'
            if ($n -eq 0) { $url = "$base/0" }
            elseif ($Arm -ceq 'C') { $url = "$base/$n" }
            $tabs += [ordered]@{ id = "tab-$n"; url = $url; title = "tab $n" }
        }
        $restore = @(0, 2, 3, 4, 5, 6 | ForEach-Object { "tab-$_" })
        if ($Arm -ceq 'C') { $acks = @('0', '1', '2', '3', '4', '5', '6') } else { $acks = @('0') }
    }
    $layout = [ordered]@{ version = 1; width = 1100; height = 700; tabs = $tabs; active_tab_id = 'tab-0' }
    $ids = @($tabs | ForEach-Object { [string]$_.id })
    return [pscustomobject]@{ Layout = $layout; TabIDs = $ids; RestoreIDs = $restore; Acks = $acks }
}

# The seed was actually used: rewritten after our write, same tab ids, same
# selection. Returns a cause token, or $null when the layout is as expected.
function Test-RamArmLayout([string]$Path, [datetime]$SeedStamp, $Plan) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { return 'layout_missing' }
    try {
        if ((Get-Item -LiteralPath $Path).LastWriteTimeUtc -le $SeedStamp) { return 'layout_not_rewritten' }
        $saved = Read-RamArmText -Path $Path -MaxBytes 1048576 -Stage layout | ConvertFrom-Json -ErrorAction Stop
        $savedIDs = @($saved.tabs | ForEach-Object { [string]$_.id })
        $activeID = [string]$saved.active_tab_id
    } catch { return 'layout_unreadable' }
    if ((($savedIDs | Sort-Object) -join ',') -ne (($Plan.TabIDs | Sort-Object) -join ',')) { return 'layout_tab_ids' }
    if ($activeID -cne 'tab-0') { return 'layout_active_tab' }
    return $null
}

function Measure-RamArmGate($Rows, $Acks, $Plan, [string]$LayoutPath, [datetime]$SeedStamp, $FinalClock = $null) {
    $missing = @()
    Assert-RamArmBudget $FinalClock final_gates
    $hosts = @($Rows | Where-Object {
            $_.msg -ceq 'cef.host.start' -and $_.platform -ceq 'windows' -and
            $_.sandbox_enabled -eq $true -and $_.startup_complete -eq $true })
    if ($hosts.Count -lt 1) { $missing += 'sandbox_host' }

    Assert-RamArmBudget $FinalClock final_gates
    $navigation = @($Rows | Where-Object { $_.msg -ceq 'browser initial navigation issued' }) | Select-Object -Last 1
    if ($null -eq $navigation -or $navigation.restored -ne $true) { $missing += 'initial_navigation' }

    Assert-RamArmBudget $FinalClock final_gates
    # Six receipts for B/C, none for A; each tab id exactly once.
    $issued = @($Rows | Where-Object { $_.msg -ceq 'browser tab restore issued' } | ForEach-Object { [string]$_.tab_id })
    if ((($issued | Sort-Object) -join ',') -ne (($Plan.RestoreIDs | Sort-Object) -join ',')) {
        $missing += 'tab_restore'
    } elseif ((@($issued | Sort-Object -Unique)).Count -ne $issued.Count) {
        $missing += 'tab_restore_duplicate'
    }

    Assert-RamArmBudget $FinalClock final_gates
    if (@($Rows | Where-Object { $_.msg -ceq 'browser wiring ready' }).Count -lt 1) { $missing += 'wiring_ready' }

    Assert-RamArmBudget $FinalClock final_gates
    $readback = @($Rows | Where-Object {
            $_.msg -ceq 'browser native visibility readback' -and $_.tab_id -ceq 'tab-0' }) | Select-Object -Last 1
    if ($null -eq $readback -or $readback.actual -isnot [bool] -or -not $readback.actual) { $missing += 'visibility_readback' }

    Assert-RamArmBudget $FinalClock final_gates
    if ((($Acks | Sort-Object) -join ',') -ne (($Plan.Acks | Sort-Object) -join ',')) {
        $missing += 'acks'
    } elseif ((@($Acks | Sort-Object -Unique)).Count -ne $Acks.Count) {
        $missing += 'acks_duplicate'
    }

    Assert-RamArmBudget $FinalClock layout
    $layoutCause = Test-RamArmLayout -Path $LayoutPath -SeedStamp $SeedStamp -Plan $Plan
    Assert-RamArmBudget $FinalClock layout
    if ($null -ne $layoutCause) { $missing += $layoutCause }

    return [pscustomobject]@{ Ready = ($missing.Count -eq 0); Missing = $missing }
}

# What "quiet" watches: ACK count and the browser readiness/visibility rows.
# Unrelated log traffic does not move it.
function Get-RamArmQuietMark($Rows, [int]$AckCount) {
    $browser = @($Rows | Where-Object {
            $_.msg -ceq 'browser initial navigation issued' -or $_.msg -ceq 'browser tab restore issued' -or
            $_.msg -ceq 'browser wiring ready' -or $_.msg -ceq 'browser native visibility readback' })
    return '{0}|{1}' -f $browser.Count, $AckCount
}
