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
        $read = 0
        while ($read -lt $buffer.Length) {
            $count = $stream.Read($buffer, $read, $buffer.Length - $read)
            if ($count -le 0) { break }
            $read += $count
        }
        if ($read -ne $buffer.Length) { throw 'ram-arm: stage=read cause=short_read' }
        if ($RequireComplete -and $buffer[$read - 1] -ne 10) { throw 'ram-arm: stage=read cause=partial_tail' }
        $end = -1
        for ($index = $read - 1; $index -ge 0; $index--) { if ($buffer[$index] -eq [byte]10) { $end = $index; break } }
        if ($end -lt 0) { return $null }
        $Offset.Value = $Offset.Value + $end + 1
        return [Text.Encoding]::UTF8.GetString($buffer, 0, $end + 1)
    } catch [IO.IOException] {
        throw 'ram-arm: stage=read cause=log_unreadable'
    } catch [UnauthorizedAccessException] {
        throw 'ram-arm: stage=read cause=log_denied'
    } finally {
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

function Add-RamArmRows($Rows, [string]$Text) {
    if ($null -eq $Text) { return }
    foreach ($line in ($Text -split "`n")) {
        $trim = $line.Trim()
        if ($trim.Length -eq 0) { continue }
        try { [void]$Rows.Add(($trim | ConvertFrom-Json -ErrorAction Stop)) } catch { throw 'ram-arm: stage=read cause=malformed_row' }
    }
}

# The gate established actual=true. Check every subsequent readback, not
# just the last in a batch: a hide followed by a show invalidates the arm.
function Assert-RamArmVisible($Rows, [string]$Path, [ref]$Offset, [string]$Stage) {
    $first = $Rows.Count
    Add-RamArmRows -Rows $Rows -Text (Read-RamArmLogTail -Path $Path -Offset $Offset -RequireComplete)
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
    $digits = @()
    try { $lines = @(Get-Content -LiteralPath $Path -ErrorAction Stop) } catch { return @() }
    foreach ($line in $lines) {
        $trim = ([string]$line).Trim()
        if ($trim.Length -gt 0) { $digits += $trim }
    }
    return $digits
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
        $saved = Get-Content -LiteralPath $Path -Raw -ErrorAction Stop | ConvertFrom-Json -ErrorAction Stop
        $savedIDs = @($saved.tabs | ForEach-Object { [string]$_.id })
        $activeID = [string]$saved.active_tab_id
    } catch { return 'layout_unreadable' }
    if ((($savedIDs | Sort-Object) -join ',') -ne (($Plan.TabIDs | Sort-Object) -join ',')) { return 'layout_tab_ids' }
    if ($activeID -cne 'tab-0') { return 'layout_active_tab' }
    return $null
}

function Measure-RamArmGate($Rows, $Acks, $Plan, [string]$LayoutPath, [datetime]$SeedStamp) {
    $missing = @()
    $hosts = @($Rows | Where-Object {
            $_.msg -ceq 'cef.host.start' -and $_.platform -ceq 'windows' -and
            $_.sandbox_enabled -eq $true -and $_.startup_complete -eq $true })
    if ($hosts.Count -lt 1) { $missing += 'sandbox_host' }

    $navigation = @($Rows | Where-Object { $_.msg -ceq 'browser initial navigation issued' }) | Select-Object -Last 1
    if ($null -eq $navigation -or $navigation.restored -ne $true) { $missing += 'initial_navigation' }

    # Six receipts for B/C, none for A; each tab id exactly once.
    $issued = @($Rows | Where-Object { $_.msg -ceq 'browser tab restore issued' } | ForEach-Object { [string]$_.tab_id })
    if ((($issued | Sort-Object) -join ',') -ne (($Plan.RestoreIDs | Sort-Object) -join ',')) {
        $missing += 'tab_restore'
    } elseif ((@($issued | Sort-Object -Unique)).Count -ne $issued.Count) {
        $missing += 'tab_restore_duplicate'
    }

    if (@($Rows | Where-Object { $_.msg -ceq 'browser wiring ready' }).Count -lt 1) { $missing += 'wiring_ready' }

    $readback = @($Rows | Where-Object {
            $_.msg -ceq 'browser native visibility readback' -and $_.tab_id -ceq 'tab-0' }) | Select-Object -Last 1
    if ($null -eq $readback -or $readback.actual -isnot [bool] -or -not $readback.actual) { $missing += 'visibility_readback' }

    if ((($Acks | Sort-Object) -join ',') -ne (($Plan.Acks | Sort-Object) -join ',')) {
        $missing += 'acks'
    } elseif ((@($Acks | Sort-Object -Unique)).Count -ne $Acks.Count) {
        $missing += 'acks_duplicate'
    }

    $layoutCause = Test-RamArmLayout -Path $LayoutPath -SeedStamp $SeedStamp -Plan $Plan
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
