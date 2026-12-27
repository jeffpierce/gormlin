# Native extension-tab witness (scratch only, never merged): can an extension's
# tabs.create land in the same embedded Chrome child? Streams: D PAGE <tag>:<clean|
# dirty>:<visible|hidden>:<true|false> and E TAB <event> <cefID> <original> <slot>
# <HWND> <GA_PARENT> <tag> <direct>. CEF ids come from load tags only. Missing evidence,
# and a default-path address row carrying the A or B tag, are INCONCLUSIVE, never a pass.
# Only this script's own processes and scratch stop.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$ExePath)
$ErrorActionPreference = 'Stop'
$deadline = 150
$clock = [Diagnostics.Stopwatch]::StartNew()
$repo = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$exe = (Resolve-Path -LiteralPath $ExePath).Path
$fixture = Join-Path $repo 'tools/witness/extension-create'
$serverScript = 'tools/witness/extension-create/native.mjs'
$scratch = Join-Path ([IO.Path]::GetTempPath()) ('gormlin-cef-native-' + [guid]::NewGuid().ToString('N'))
$profile = Join-Path $scratch 'profile'
$tracePath = Join-Path $scratch 'tabs.trace'
$serverOut = Join-Path $scratch 'server.stdout.log'
$serverErr = Join-Path $scratch 'server.stderr.log'
$appOut = Join-Path $scratch 'app.stdout.log'
$appErr = Join-Path $scratch 'app.stderr.log'
$logPath = Join-Path $profile 'logs/gormlin.log.jsonl'; $markerPath = Join-Path $profile 'logs/last-exit.json'
$verdicts = [ordered]@{}
$verdict = 'FAIL:harness'

# Every check prints one bounded scalar line, so a failure keeps the evidence
# that produced it. Insertion order is the report order.
function Judge([string]$name, [string]$state, [string]$detail = '') {
    $verdicts[$name] = $state
    Write-Host ('CHECK {0} {1}{2}' -f $name, $state, $(if ($detail) { ' ' + $detail } else { '' }))
}
function Test-ProcessAlive($process) { return ($null -ne $process) -and (-not $process.HasExited) }
# D's stdout: the A URL first, then PAGE and RESULT scalars only. Anything else
# is kept as one short diagnostic token; the URL is never echoed.
function Read-ServerState([string]$path) {
    $state = [pscustomobject]@{ url = $null; pages = @(); result = $null; other = @() }
    if (-not (Test-Path -LiteralPath $path)) { return $state }
    foreach ($line in @(Get-Content -LiteralPath $path -TotalCount 400 -ErrorAction SilentlyContinue)) {
        $text = "$line".Trim()
        if ($text.Length -eq 0 -or $text.Length -gt 200) { continue }
        if ($line -cmatch '^http://127\.0\.0\.1:[1-9][0-9]{0,4}/native/[0-9a-f]{32}/A$') { if (-not $state.url) { $state.url = $text } }
        elseif ($text -match '^PAGE ([AB]:(?:clean|dirty):(?:visible|hidden):(?:true|false))$') { $state.pages += $Matches[1] }
        elseif ($text -match '^RESULT (OK:\d{1,10}:\d{1,10}:\d{1,10}|FAIL:[a-z0-9_.:-]{1,64})$') { $state.result = $Matches[1] }
        elseif ($text -cmatch '^(TIMEOUT|ERROR)\b') { $state.other += $Matches[1] }
    }
    $state.pages = @($state.pages | Select-Object -Unique)
    return $state
}
# E's trace: TAB <event> <cefID> <original> <slot> <HWND> <GA_PARENT> <tag> <direct>; n is the
# file order, which is the order the lifecycle actually ran in.
function Read-TraceRows([string]$path) {
    $rows = @()
    if (-not (Test-Path -LiteralPath $path)) { return ,$rows }
    $index = 0
    # A single extra line is enough to disqualify the entire trace: a later
    # default address or duplicate tagged load could overturn the result.
    $lines = @(Get-Content -LiteralPath $path -TotalCount 601 -ErrorAction Stop)
    if ($lines.Count -gt 600) { Judge 'trace-limit' 'veto' 'over-600' }
    foreach ($line in $lines) {
        $text = "$line".Trim()
        if ($text -match '^TAB ([a-z-]{2,15}) (\d{1,10}) (\d{1,10}) (\d{1,10}) (\d{1,20}) (\d{1,20}) ([AB-]) ([01])$') {
            # The shim writes signed C ints as unsigned decimals, including -1 as 4294967295.
            $rows += [pscustomobject]@{ n = $index; event = $Matches[1]; cef = [long]$Matches[2]; original = [long]$Matches[3];
                slot = [long]$Matches[4]; hwnd = [long]$Matches[5]; parent = [long]$Matches[6]; tag = $Matches[7]; direct = [int]$Matches[8] }
        }
        $index++
    }
    return ,$rows
}
# Bounded memory sample by PID and role at the A and B stages: the question is
# whether a second browser appeared or the one child did the extra work.
function Write-Sample([string]$stage, [int]$rootPid) {
    $rows = @()
    $self = Get-Process -Id $rootPid -ErrorAction SilentlyContinue
    if ($self) { $rows += ('SAMPLE {0} browser {1} {2} {3}' -f $stage, $rootPid, [long]$self.PrivateMemorySize64, [long]$self.WorkingSet64) }
    $seen = 0
    foreach ($child in @(Get-CimInstance Win32_Process -Filter "ParentProcessId = $rootPid" -ErrorAction SilentlyContinue)) {
        if ("$($child.Name)" -ine [IO.Path]::GetFileName($exe)) { continue }
        if ("$($child.CommandLine)" -notmatch '(?:^|\s)"?--type=([^"\s]+)') { continue }
        if ($Matches[1] -notin @('renderer', 'gpu-process', 'utility')) { continue }
        $row = Get-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
        if (-not $row) { continue }
        $rows += ('SAMPLE {0} {1} {2} {3} {4}' -f $stage, $Matches[1], $child.ProcessId, [long]$row.PrivateMemorySize64, [long]$row.WorkingSet64)
        $seen++
        if ($seen -ge 6) { break }
    }
    foreach ($row in @($rows | Select-Object -First 7)) { Write-Host $row }
}
# The ordinary Home receipt the sandbox witness also requires, so a probe pass
# cannot come from a host that never committed its normal startup address.
function Test-HomeReceipt([string]$path) {
    $start = 0; $seen = 0; $probe = @(); $shell = [long]0
    if (-not (Test-Path -LiteralPath $path)) { return @($start, $seen, $probe, $shell) }
    foreach ($line in @(Get-Content -LiteralPath $path -Tail 4000 -ErrorAction SilentlyContinue)) {
        if ($line -notmatch '"receipt":true') { continue }
        try { $row = $line | ConvertFrom-Json -ErrorAction Stop } catch { continue }
        if ($row.msg -ceq 'cef.host.start' -and $row.platform -ceq 'windows' -and $row.startup_complete -eq $true) { $start++ }
        elseif ($row.msg -ceq 'browser history address observed' -and "$($row.target_url)" -match '^gormlin://home(?:/|$)') { $seen++ }
        elseif ("$($row.msg)" -clike 'native tab probe*') {
            # Only the message kind and stage reach CI: causes can carry paths.
            if ("$($row.stage)" -ceq 'shell' -and "$($row.shell_hwnd)" -match '^\d{1,20}$') { $shell = [long]"$($row.shell_hwnd)" }
            $kind = ("$($row.msg)".Substring(16).Trim() + '/' + "$($row.stage)") -replace '[^a-z0-9_/-]', ''
            if ($probe.Count -lt 8) { $probe += $kind.Substring(0, [Math]::Min(32, $kind.Length)) }
        }
    }
    return @($start, $seen, $probe, $shell)
}

$proc = $null
$node = $null
$saved = @{}
try {
    New-Item -ItemType Directory -Path $profile -Force | Out-Null
    '{"Onboarding":"skipped"}' | Set-Content -LiteralPath (Join-Path $profile 'gormlin.json') -Encoding utf8
    if (-not (Test-Path -LiteralPath $fixture)) { Judge 'fixture' 'missing' }
    # The probe child alone sees the fixture, the A page and the trace sink.
    foreach ($name in @('GORMLIN_CEF_DIR', 'GORMLIN_TAB_FIXTURE', 'GORMLIN_TAB_URL', 'GORMLIN_TAB_TRACE')) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name)
        Remove-Item -LiteralPath ("Env:$name") -ErrorAction SilentlyContinue
    }
    $urlA = $null
    if (Get-Command node -ErrorAction SilentlyContinue) {
        $node = Start-Process -FilePath 'node' -ArgumentList @($serverScript) -WorkingDirectory $repo `
            -RedirectStandardOutput $serverOut -RedirectStandardError $serverErr -PassThru -WindowStyle Hidden
        do {
            $urlA = (Read-ServerState $serverOut).url
            if ($urlA -or $node.HasExited) { break }
            Start-Sleep -Milliseconds 150
        } while ($clock.Elapsed.TotalSeconds -lt 30)
    }
    if (-not $urlA) {
        Judge 'server' 'missing' 'no-a-url'
    } else {
        $env:GORMLIN_TAB_FIXTURE = $fixture
        $env:GORMLIN_TAB_URL = $urlA
        $env:GORMLIN_TAB_TRACE = $tracePath
        $argv = @(('--data-root="{0}"' -f $profile), '--autorun-stage=browser', '--no-activation-registration',
            '--log-level=info', '--exit-after-seconds=80')
        $proc = Start-Process -FilePath $exe -ArgumentList $argv -WorkingDirectory (Split-Path -Parent $exe) `
            -RedirectStandardOutput $appOut -RedirectStandardError $appErr -PassThru
        foreach ($name in @('GORMLIN_TAB_FIXTURE', 'GORMLIN_TAB_URL', 'GORMLIN_TAB_TRACE')) {
            [Environment]::SetEnvironmentVariable($name, $saved[$name])
        }
        $pages = @(); $result = $null; $other = @(); $traceRows = @()
        $sampledA = $false; $sampledB = $false
        do {
            $state = Read-ServerState $serverOut
            $pages = @($state.pages); $result = $state.result; $other = @($state.other)
            if ($proc.HasExited) { break }
            if (-not $sampledA -and @($pages | Where-Object { $_.StartsWith('A:') }).Count -gt 0) { Write-Sample 'A' $proc.Id; $sampledA = $true }
            if (-not $sampledB -and @($pages | Where-Object { $_.StartsWith('B:') }).Count -gt 0) { Write-Sample 'B' $proc.Id; $sampledB = $true }
            if ($clock.Elapsed.TotalSeconds -ge $deadline) { break }
            Start-Sleep -Milliseconds 250
        } while ($true)
        # Shutdown writes its last close lines as it ends: take the final readings
        # after the exit, not at the poll that saw it.
        $state = Read-ServerState $serverOut
        $pages = @($state.pages); $result = $state.result; $other = @($state.other)
        # Keep the server evidence even if the native trace cannot be read.
        foreach ($body in @($pages | Select-Object -First 12)) { Write-Host ('D PAGE {0}' -f $body) }
        if ($result) { Write-Host ('D RESULT {0}' -f $result) }
        foreach ($line in @($other | Select-Object -First 2)) { Write-Host ('D OTHER {0}' -f $line) }
        $traceRows = Read-TraceRows $tracePath
        foreach ($row in @($traceRows | Select-Object -First 24)) {
            Write-Host ('E TAB {0} {1} {2} {3} {4} {5} {6} {7}' -f $row.event, $row.cef, $row.original, $row.slot, $row.hwnd, $row.parent, $row.tag, $row.direct)
        }
        if ($traceRows.Count -gt 24) { Write-Host ('E COUNT {0}' -f $traceRows.Count) }

        $loadA = @($traceRows | Where-Object { $_.event -ceq 'load' -and $_.tag -ceq 'A' })
        $loadB = @($traceRows | Where-Object { $_.event -ceq 'load' -and $_.tag -ceq 'B' })
        $a = if ($loadA.Count -eq 1) { $loadA[0].cef } else { -1 }
        $b = if ($loadB.Count -eq 1) { $loadB[0].cef } else { -1 }
        # A CEF browser, not an extension tab id: the load tags are the only join.
        # Exactly one load row per tag, counted before any deduplication: two rows
        # for one tag leave the join ambiguous whatever their ids say.
        if ($loadA.Count -eq 0 -or $loadB.Count -eq 0) { Judge 'cef-tags' 'missing' ('rows={0}/{1}' -f $loadA.Count, $loadB.Count) }
        elseif ($loadA.Count -ne 1 -or $loadB.Count -ne 1) { Judge 'cef-tags' 'fail' ('rows={0}/{1}' -f $loadA.Count, $loadB.Count) }
        elseif ($a -le 0 -or $b -le 0 -or $a -gt [int]::MaxValue -or $b -gt [int]::MaxValue) { Judge 'cef-tags' 'missing' ('a={0} b={1}' -f $a, $b) }
        elseif ($a -eq $b) { Judge 'cef-tags' 'fail' 'same-id' }
        else { Judge 'cef-tags' 'pass' ('a={0} b={1}' -f $a, $b) }
        # If the app's own default window creation carried either tagged URL to its
        # address bar, the extension did not own the load: diagnostic, never a pass.
        $defaultTagged = @($traceRows | Where-Object { $_.event -ceq 'default-address' -and $_.tag -in @('A', 'B') })
        if ($defaultTagged.Count -gt 0) { Judge 'default-path' 'veto' ('rows={0}' -f $defaultTagged.Count) }
        else { Judge 'default-path' 'pass' }

        $life = @($traceRows | Where-Object { $a -gt 0 -and $_.cef -eq $a })
        $aDone = @($life | Where-Object event -ceq 'done')
        $aClose = @($life | Where-Object event -ceq 'close')
        $bCreate = @($traceRows | Where-Object { $b -gt 0 -and $_.cef -eq $b -and $_.event -ceq 'create' })
        $bClose = @($traceRows | Where-Object { $b -gt 0 -and $_.cef -eq $b -and $_.event -ceq 'close' })
        # A keeps one shim slot from adoption through load and close.
        if ($aDone.Count -eq 0 -or $loadA.Count -eq 0 -or $aClose.Count -eq 0) { Judge 'a-slot' 'missing' 'line-gap' }
        else {
            $detail = ('{0}/{1}/{2}' -f $aDone[0].slot, $loadA[0].slot, $aClose[0].slot)
            if ($aDone[0].slot -gt 0 -and $aDone[0].slot -le [int]::MaxValue -and $aDone[0].slot -eq $loadA[0].slot -and $loadA[0].slot -eq $aClose[0].slot) { Judge 'a-slot' 'pass' $detail }
            else { Judge 'a-slot' 'fail' $detail }
        }
        if ($b -le 0 -or $bCreate.Count -eq 0) { Judge 'b-original' 'missing' }
        elseif ($bCreate[0].original -eq $a) { Judge 'b-original' 'pass' ('{0}={1}' -f $bCreate[0].original, $a) }
        else { Judge 'b-original' 'fail' ('original={0} a={1}' -f $bCreate[0].original, $a) }
        $bSlots = @($loadB | ForEach-Object { $_.slot })
        if ($bSlots.Count -eq 0) { Judge 'b-slot-zero' 'missing' }
        elseif ($bSlots[0] -eq 0 -and @($bSlots | Select-Object -Unique).Count -eq 1) { Judge 'b-slot-zero' 'pass' '0' }
        else { Judge 'b-slot-zero' 'fail' (@($bSlots | Select-Object -Unique) -join ',') }
        if ($aClose.Count -eq 0 -or $bClose.Count -eq 0) { Judge 'close-order' 'missing' }
        elseif ($bClose[0].n -lt $aClose[0].n) { Judge 'close-order' 'pass' ('{0}<{1}' -f $bClose[0].n, $aClose[0].n) }
        else { Judge 'close-order' 'fail' ('{0}>{1}' -f $bClose[0].n, $aClose[0].n) }
        # The embed question is decided at the tagged loads, not at creation.
        $parent = [long]0
        if ($loadA.Count -eq 0 -or $loadB.Count -eq 0) { Judge 'same-embed-hwnd' 'missing' 'no-load' }
        else {
            $ha = [long]$loadA[0].hwnd; $hb = [long]$loadB[0].hwnd
            $pa = [long]$loadA[0].parent; $pb = [long]$loadB[0].parent
            $parent = $pa
            if ($ha -le 0 -or $hb -le 0) { Judge 'same-embed-hwnd' 'missing' ('a={0} b={1}' -f $ha, $hb) }
            elseif ($ha -ne $hb) { Judge 'same-embed-hwnd' 'fail' ('a={0} b={1}' -f $ha, $hb) }
            elseif ($pa -le 0 -or $pb -le 0) { Judge 'same-embed-hwnd' 'missing' ('p={0}/{1}' -f $pa, $pb) }
            elseif ($pa -ne $pb) { Judge 'same-embed-hwnd' 'fail' ('pa={0} pb={1}' -f $pa, $pb) }
            else { Judge 'same-embed-hwnd' 'pass' ('hwnd={0} parent={1}' -f $ha, $pa) }
        }
        # The shell handle is the app's own receipt of its actual window; both loads
        # must sit directly under it as WS_CHILD windows (GA_PARENT, never an owner).
        $receipt = Test-HomeReceipt $logPath
        $shellHwnd = [long]$receipt[3]
        $loose = @(@($loadA) + @($loadB) | Where-Object { $_.direct -ne 1 -or $_.parent -ne $shellHwnd })
        if ($parent -le 0 -or $loadA.Count -eq 0 -or $loadB.Count -eq 0) { Judge 'parent-shell' 'missing' 'no-parent' }
        elseif ($shellHwnd -le 0) { Judge 'parent-shell' 'missing' 'no-shell-hwnd' }
        elseif ($loose.Count -eq 0) { Judge 'parent-shell' 'pass' ('shell={0} parent={1}' -f $shellHwnd, $parent) }
        else { Judge 'parent-shell' 'fail' ('shell={0} pa={1} da={2} pb={3} db={4}' -f $shellHwnd, $loadA[0].parent, $loadA[0].direct, $loadB[0].parent, $loadB[0].direct) }

        if (-not $result) { Judge 'result-ok' 'missing' }
        elseif ($result -clike 'FAIL:*') { Judge 'result-ok' 'fail' $result.Substring(5) }
        elseif ($result -cmatch '^OK:(\d{1,10}):(\d{1,10}):(\d{1,10})$') {
            $tabA = [long]$Matches[1]; $tabB = [long]$Matches[2]; $window = [long]$Matches[3]
            if ($tabA -gt 0 -and $tabB -gt 0 -and $window -gt 0 -and $tabA -ne $tabB) { Judge 'result-ok' 'pass' ('{0} {1} {2}' -f $tabA, $tabB, $window) }
            else { Judge 'result-ok' 'fail' 'ok-shape' }
        } else { Judge 'result-ok' 'fail' 'ok-format' }

        foreach ($tag in @('A', 'B')) {
            $bodies = @($pages | Where-Object { $_.StartsWith($tag + ':') })
            $name = 'page-' + $tag.ToLower() + '-clean'
            if ($bodies.Count -eq 0) { Judge $name 'missing' }
            else {
                $dirty = @($bodies | Where-Object { $_.StartsWith($tag + ':dirty:') }).Count
                if ($dirty -gt 0) { Judge $name 'fail' ('dirty={0}' -f $dirty) }
                else { Judge $name 'pass' ('clean={0}' -f $bodies.Count) }
            }
        }
        $probe = @($receipt[2])
        if ($probe -contains '/create') { Judge 'probe-create' 'pass' }
        elseif ($probe.Count -gt 0) { Judge 'probe-create' 'fail' ($probe -join ',') }
        else { Judge 'probe-create' 'missing' 'no-receipt' }
        if ($receipt[0] -gt 0 -and $receipt[1] -gt 0) { Judge 'home-receipt' 'pass' ('{0} {1}' -f $receipt[0], $receipt[1]) }
        else { Judge 'home-receipt' 'missing' ('{0} {1}' -f $receipt[0], $receipt[1]) }
        if (-not $proc.HasExited) {
            Judge 'host-exit' 'missing' $(if ($clock.Elapsed.TotalSeconds -ge $deadline) { 'deadline' } else { 'running' })
        } elseif ($proc.ExitCode -eq 0) { Judge 'host-exit' 'pass' '0' }
        else { Judge 'host-exit' 'fail' $proc.ExitCode }
        $marker = $null
        if (Test-Path -LiteralPath $markerPath) {
            try { $marker = Get-Content -LiteralPath $markerPath -Raw -ErrorAction Stop | ConvertFrom-Json -ErrorAction Stop } catch { $marker = $null }
        }
        if ($null -eq $marker) { Judge 'exit-marker' 'missing' }
        elseif ("$($marker.state)" -ceq 'clean' -and [int]$marker.pid -eq $proc.Id -and "$($marker.ended_by)" -ceq 'shutdown') {
            Judge 'exit-marker' 'pass' ('{0} {1} {2}' -f $marker.state, $marker.pid, $marker.ended_by)
        } else { Judge 'exit-marker' 'fail' ('{0} {1} {2}' -f $marker.state, $marker.pid, $marker.ended_by) }
    }

    $fails = @($verdicts.Keys | Where-Object { $verdicts[$_] -ceq 'fail' })
    $absent = @($verdicts.Keys | Where-Object { $verdicts[$_] -in @('missing', 'veto') })
    $verdict = if ($verdicts['trace-limit'] -ceq 'veto') { 'INCONCLUSIVE:trace-limit' }
        elseif ($fails.Count -gt 0) { 'FAIL:' + $fails[0] }
        elseif ($absent.Count -gt 0) { 'INCONCLUSIVE:' + $absent[0] } else { 'PASS' }
} catch {
    Write-Host ('HARNESS {0} ScriptLineNumber={1} offset={2}' -f $_.Exception.GetType().Name,
        [int]$_.InvocationInfo.ScriptLineNumber, [int]$_.InvocationInfo.OffsetInLine)
    $verdict = 'FAIL:harness'
} finally {
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    if (Test-ProcessAlive $proc) {
        Write-Host 'CLEANUP host'
        if ($proc.CloseMainWindow()) { [void]$proc.WaitForExit(8000) }
        if (-not $proc.HasExited) { & taskkill.exe /PID $proc.Id /T /F | Out-Null }
    }
    if (Test-ProcessAlive $node) { Write-Host 'CLEANUP server'; Stop-Process -Id $node.Id -Force -ErrorAction SilentlyContinue }
    Start-Sleep -Milliseconds 300
    Remove-Item -LiteralPath $scratch -Recurse -Force -ErrorAction SilentlyContinue
}

if ($verdicts['default-path'] -ceq 'veto') { $verdict = 'INCONCLUSIVE:default-path' }
Write-Host ('RESULT NATIVE-TABS ' + $verdict)
if ($verdict -cne 'PASS') { exit 1 }
