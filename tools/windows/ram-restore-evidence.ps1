# Evidence readers for the RAM restore witness. Dot-sourced by
# tools/windows/ram-restore-arm.ps1 and by tools/windows/witness-ram-restore.ps1.
# Nothing here prints logs, paths, URLs or app error text: a failure is a fixed
# token plus at most a protocol index (a page number or a stage number).
#
# Two proofs rest on this file, and neither reads the app's log:
#   ledger  D/get-N and D/ack-N hold one nonce per real page GET, so a page
#           loaded twice, or acknowledged by a different load, cannot pass.
#           D/result-S holds the nonce the witness re-read from the live page,
#           so it must equal the nonce the server issued for stage S's target
#           (targets run 1, 0, 1, 0). Equal nonces on the repeat visits are the
#           proof that the document was never reloaded: a reload would rewrite
#           get-N with a fresh nonce and break that equality. The ledger also
#           owns its whole name namespace: a get-/ack-/result-/release- name
#           that is not an exact canonical plain file invalidates it.
#   layout  window-layout.json rewritten after our seed, holding the seven
#           seeded tabs as exact ordered id/url pairs and the active tab the
#           arm expects.
#
# Everything read is bounded: one value file at a time under a byte cap, and one
# directory inventory under an entry cap.

# Read one whole value file under a hard byte cap. A short read, a change in
# size, invalid UTF-8 or a byte order mark is not evidence, so the caller gets a
# token: never a partial or silently repaired string.
function Read-RestoreValue([string]$Path, [int]$MaxBytes) {
    $stream = $null
    try {
        $stream = [IO.FileStream]::new($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read,
            ([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
        $length = $stream.Length
        if ($length -gt $MaxBytes) { throw 'ram-restore: value cause=too_large' }
        $buffer = [byte[]]::new([int]$length)
        $stream.ReadExactly($buffer, 0, $buffer.Length)
        if ($stream.Length -ne $length) { throw 'ram-restore: value cause=size_changed' }
        $text = [Text.UTF8Encoding]::new($false, $true).GetString($buffer)
        if ($text.StartsWith([string]([char]0xFEFF), [StringComparison]::Ordinal)) {
            throw 'ram-restore: value cause=bom'
        }
        return $text
    } catch {
        # Our own tokens pass through; everything else (missing, denied,
        # invalid UTF-8) becomes one token, so no path or system message can
        # reach a report.
        if ($_.Exception.Message -like 'ram-restore: *') { throw }
        throw 'ram-restore: value cause=unreadable'
    } finally {
        if ($null -ne $stream) { $stream.Dispose() }
    }
}

# True iff the ledger holds exactly the GET/ACK set this mode and stage can have
# produced, every pair agrees on one nonce of its own, and every result published
# up to this step re-read the nonce of its stage's target. False means still
# arriving; a token means the ledger can never become true.
function Test-RestoreLedger([string]$Dir, [string]$Mode, [int]$Step) {
    if ($Mode -cne 'eager' -and $Mode -cne 'deferred') { throw 'ram-restore: ledger cause=mode' }
    if ($Step -lt 0 -or $Step -gt 3) { throw 'ram-restore: ledger cause=step' }
    if (-not $Dir) { throw 'ram-restore: ledger cause=dir' }
    if (-not (Test-Path -LiteralPath $Dir -PathType Container)) { return $false }

    # Eager loads all seven pages before stage 0, so its GET set is complete
    # from the start. Deferred loads only the seed's selected tab-1 at stage 0
    # and tab-0 when the stage 1 switch reaches it; no later stage is a new page.
    $expected = @(0, 1, 2, 3, 4, 5, 6)
    if ($Mode -ceq 'deferred') {
        $expected = @(1)
        if ($Step -ge 1) { $expected = @(0, 1) }
    }
    $targets = @(1, 0, 1, 0)

    $gets = @{}
    $acks = @{}
    $results = @{}
    $seen = 0
    try {
        # Files and directories alike: a directory that mimics a witness name is
        # not evidence either. Unrelated app files, and the publishers' dot-leading
        # atomic temps (.pub-<pid>-<seq>.tmp, .result-S.<random>.tmp), do not claim
        # this namespace and pass by untouched.
        $inventory = [IO.DirectoryInfo]::new($Dir)
        foreach ($item in $inventory.EnumerateFileSystemInfos('*', [IO.SearchOption]::TopDirectoryOnly)) {
            if (++$seen -gt 4096) { throw 'ram-restore: ledger cause=inventory_limit' }
            $name = $item.Name
            if ($name -notmatch '\A(get|ack|result|release)-') { continue }
            # A name that claims the namespace must be exactly canonical: ASCII
            # digits only, no leading zero, lowercase, and a plain visible file.
            # Anything else (non-numeric, wrong casing, a directory, a hidden or
            # system entry) is a lookalike and can never become true evidence.
            if ($name -cnotmatch '\A(get|ack|result|release)-([0-9]+)\z') {
                throw 'ram-restore: ledger cause=inventory_name'
            }
            $kind = $Matches[1]
            # Bounded before the cast: a runaway digit string must be a token,
            # not a raw conversion error.
            if ($Matches[2].Length -gt 9) { throw 'ram-restore: ledger cause=inventory_name' }
            $index = [int]$Matches[2]
            # Only the exact canonical name counts, so a stray leading zero cannot
            # pass as the same page twice.
            if ($name -cne ($kind + '-' + $index)) { throw 'ram-restore: ledger cause=inventory_name' }
            if (-not ($item -is [IO.FileInfo])) { throw 'ram-restore: ledger cause=inventory_name' }
            if (($item.Attributes -band ([IO.FileAttributes]::Hidden -bor [IO.FileAttributes]::System)) -ne 0) {
                throw 'ram-restore: ledger cause=inventory_name'
            }
            $entry = $item.FullName
            if ($kind -ceq 'result') {
                if ($index -gt 3) { throw ('ram-restore: ledger cause=unexpected_result index=' + $index) }
                $results[$index] = $entry
                continue
            }
            if ($kind -ceq 'release') {
                if ($index -lt 1 -or $index -gt 3) { throw ('ram-restore: ledger cause=unexpected_release index=' + $index) }
                continue
            }
            if ($index -cnotin $expected) {
                throw ('ram-restore: ledger cause=unexpected_' + $kind + ' index=' + $index)
            }
            if ($kind -ceq 'ack') { $acks[$index] = $entry } else { $gets[$index] = $entry }
        }
    } catch {
        if ($_.Exception.Message -like 'ram-restore: *') { throw }
        throw 'ram-restore: ledger cause=inventory_unreadable'
    }

    foreach ($index in $expected) {
        if (-not $gets.ContainsKey($index) -or -not $acks.ContainsKey($index)) { return $false }
    }

    $nonces = @{}
    $issued = @{}
    foreach ($index in $expected) {
        $get = Read-RestoreValue -Path $gets[$index] -MaxBytes 32
        $ack = Read-RestoreValue -Path $acks[$index] -MaxBytes 32
        if ($get -cnotmatch '\A[0-9a-f]{32}\z') { throw ('ram-restore: ledger cause=get_nonce index=' + $index) }
        if ($ack -cnotmatch '\A[0-9a-f]{32}\z') { throw ('ram-restore: ledger cause=ack_nonce index=' + $index) }
        if ($get -cne $ack) { throw ('ram-restore: ledger cause=ack_mismatch index=' + $index) }
        if ($issued.ContainsKey($get)) { throw ('ram-restore: ledger cause=nonce_reused index=' + $index) }
        $issued[$get] = $true
        $nonces[$index] = $get
    }

    for ($stage = 0; $stage -le $Step; $stage++) {
        if (-not $results.ContainsKey($stage)) { return $false }
        $value = Read-RestoreValue -Path $results[$stage] -MaxBytes 32
        if ($value -cnotmatch '\A[0-9a-f]{32}\z') { throw ('ram-restore: ledger cause=result_nonce index=' + $stage) }
        if ($value -cne $nonces[$targets[$stage]]) { throw ('ram-restore: ledger cause=result_mismatch index=' + $stage) }
    }
    return $true
}

# True iff the app wrote window-layout.json after our seed and it holds the seven
# seeded tabs in order as exact id/url pairs with this active tab. A missing or
# stale file, or an active tab not yet written, is false: the session is
# persisted about once a second, so the active tab can lag the switch that
# caused it. A rewritten file whose tabs are not our seed, or whose JSON does not
# parse (the app replaces it whole, so a read never tears), can never become
# true, so it is a token.
function Test-RestoreLayout([string]$Dir, [string]$Base, [datetime]$SeedStamp, [int]$Active) {
    if (-not $Base -or $Base.EndsWith('/')) { throw 'ram-restore: layout cause=base' }
    if ($Active -lt 0 -or $Active -gt 6) { throw 'ram-restore: layout cause=active' }
    if (-not $Dir) { throw 'ram-restore: layout cause=dir' }
    $path = Join-Path $Dir 'window-layout.json'

    try {
        if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { return $false }
        $stamp = (Get-Item -LiteralPath $path).LastWriteTimeUtc.ToUniversalTime()
    } catch { return $false }
    if ($stamp -le $SeedStamp.ToUniversalTime()) { return $false }

    $raw = Read-RestoreValue -Path $path -MaxBytes 1048576
    try { $saved = ConvertFrom-Json -InputObject $raw -ErrorAction Stop }
    catch { throw 'ram-restore: layout cause=json' }

    $tabs = @($saved.tabs)
    if ($tabs.Count -ne 7) { throw 'ram-restore: layout cause=tab_count' }
    for ($index = 0; $index -lt 7; $index++) {
        $tab = $tabs[$index]
        if ($null -eq $tab) { throw ('ram-restore: layout cause=tab_shape index=' + $index) }
        if ([string]($tab.id) -cne ('tab-' + $index)) { throw ('ram-restore: layout cause=tab_id index=' + $index) }
        if ([string]($tab.url) -cne ($Base + '/' + $index)) { throw ('ram-restore: layout cause=tab_url index=' + $index) }
    }
    if ([string]($saved.active_tab_id) -cne ('tab-' + $Active)) { return $false }
    return $true
}
