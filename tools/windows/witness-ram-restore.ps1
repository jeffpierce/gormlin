# Hosted-only saved-tab witness: four isolated launches, one origin.
# Print synthetic scalars, exempt bare socket counts and fixed tokens only. Never upload the root.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$ExePath)

$ErrorActionPreference = 'Stop'
$script:stage = 'start'

$script:tokenPattern = $null # Built with the arm's exact Go allowlist after dot-sourcing.

# Root/server-failure, when the page server fails first, may name one fixed
# stage/cause token. Only these exact strings — the server's own vocabulary,
# reconciled at the join — may reach CI; anything else is raw and is dropped.
$script:serverFailureTokens = @(
    'stage=serve cause=incomplete_headers', 'stage=serve cause=premature_close', 'stage=serve cause=page_method', 'stage=serve cause=page_body', 'stage=serve cause=duplicate_get', 'stage=serve cause=get_budget'
    'stage=serve cause=get_write', 'stage=serve cause=ack_method', 'stage=serve cause=ack_body', 'stage=serve cause=ack_unexpected', 'stage=serve cause=duplicate_ack', 'stage=serve cause=ack_nonce'
    'stage=serve cause=ack_write', 'stage=serve cause=stop_method', 'stage=serve cause=stop_body', 'stage=serve cause=route', 'stage=serve cause=aborted', 'stage=serve cause=request_error'
    'stage=serve cause=response_error', 'stage=serve cause=budget', 'stage=serve cause=late', 'stage=serve cause=unexpected_failure', 'stage=serve cause=connection_budget'
    'stage=serve cause=client_error_used', 'stage=serve cause=client_error_bytes', 'stage=serve cause=client_error_other', 'stage=serve cause=bare_count_write'
    'stage=serve cause=client_error_untracked', 'stage=serve cause=client_error_unproven'
    'stage=serve cause=drop_request', 'stage=serve cause=timeout', 'stage=args cause=missing_root', 'stage=args cause=root_not_directory', 'stage=args cause=root_unreadable', 'stage=listen cause=failed'
    'stage=port cause=unbound', 'stage=port cause=write_failed', 'stage=life cause=expired', 'stage=stop cause=undrained', 'stage=stop cause=signal'
)

function Format-Signed([long]$Value) {
    if ($Value -gt 0) { return ('+' + $Value.ToString()) }
    return $Value.ToString()
}

# Request, exit wait and forced-stop wait each get at most 5s, sharing the
# 20s deadline with disposal and the final four bounded ledger reads.
function Get-RestoreStopWait($Clock) {
    return [int][Math]::Clamp((20000L - $Clock.ElapsedMilliseconds), 0L, 5000L)
}

# Require POST /stop and clean exit; force-kill only our own node process.
function Stop-RestoreServer($Server, [int]$Port, $Clock) {
    if ($null -eq $Server) { return '' }
    $problem = ''
    if ($Server.HasExited) { $problem = 'server-early-exit' }
    elseif ($Port -gt 0) {
        $client = $null
        $response = $null
        try {
            $handler = [Net.Http.HttpClientHandler]::new()
            $handler.UseProxy = $false
            $handler.AllowAutoRedirect = $false
            $client = [Net.Http.HttpClient]::new($handler)
            $client.MaxResponseContentBufferSize = 1024
            if ((Get-RestoreStopWait $Clock) -le 0) { throw 'stop deadline' }
            $request = $client.PostAsync(('http://127.0.0.1:{0}/stop' -f $Port), $null)
            if (-not $request.Wait((Get-RestoreStopWait $Clock))) { throw 'stop request timeout' }
            $response = $request.Result
            if ([int]$response.StatusCode -ne 200) { throw 'stop refused' }
        } catch { $problem = 'server-stop-request' }
        finally {
            if ($null -ne $response) { $response.Dispose() }
            if ($null -ne $client) { $client.Dispose() }
        }
        $null = $Server.WaitForExit((Get-RestoreStopWait $Clock))
    }
    if ($Server.HasExited) {
        if ($null -eq $Server.ExitCode) { $problem = 'server-exit-unknown' }
        elseif ([int]$Server.ExitCode -ne 0) { $problem = 'server-exit' }
    } else {
        $problem = 'server-forced'
        try { $Server.Kill() } catch { $problem = 'server-kill-failed' }
        if (-not $Server.WaitForExit((Get-RestoreStopWait $Clock))) { $problem = 'server-kill-failed' }
    }
    return $problem
}

# port.txt is published atomically once the listener is ready; require a valid
# decimal in range within the contract's 10s startup bound.
function Wait-RestorePort([string]$Root, $Server, $Clock) {
    $portFile = Join-Path $Root 'port.txt'
    while ($Clock.ElapsedMilliseconds -lt 10000) {
        if ($Server.HasExited) { throw 'server exited before reporting a port' }
        if (Test-Path -LiteralPath $portFile -PathType Leaf) {
            try { $text = [string](Read-RestoreValue -Path $portFile -MaxBytes 5) } catch { throw 'port file unreadable' }
            $port = 0
            if ($text -and [int]::TryParse($text.Trim(), [ref]$port) -and $port -ge 1 -and $port -le 65535) {
                return $port
            }
            throw 'port file invalid'
        }
        $remaining = 10000 - $Clock.ElapsedMilliseconds
        if ($remaining -le 0) { break }
        Start-Sleep -Milliseconds ([Math]::Min(100, [int]$remaining))
    }
    throw 'no valid port within 10 seconds'
}

# A bare TCP connect proves the listener answers before four 85s arms depend on
# it; it sends no HTTP request, so it consumes no page, GET or ACK traffic.
function Test-RestoreListener([int]$Port, $Clock) {
    if ($Clock.ElapsedMilliseconds -ge 10000) { return $false }
    $client = [System.Net.Sockets.TcpClient]::new()
    try {
        $connect = $client.ConnectAsync('127.0.0.1', $Port)
        $remaining = 10000 - $Clock.ElapsedMilliseconds
        return ($remaining -gt 0 -and $connect.Wait([int]$remaining) -and $client.Connected)
    } finally {
        $client.Dispose()
    }
}

# One file per tab the server actually answered, so the set is countable after
# the drain. Seven bounded probes; never a directory inventory.
function Get-RestoreGetCount([string]$Dir) {
    $count = 0
    for ($n = 0; $n -le 6; $n++) {
        if (Test-Path -LiteralPath (Join-Path $Dir ('get-{0}' -f $n)) -PathType Leaf) { $count++ }
    }
    return $count
}

# Optional first failure: capped ASCII and exact membership, never the raw file.
function Read-RestoreServerFailure([string]$Root) {
    if ([string]::IsNullOrEmpty($Root)) { return '' }
    try { $text = Read-RestoreValue -Path (Join-Path $Root 'server-failure') -MaxBytes 128 }
    catch { return '' }
    if ($text -cmatch '\A[ -~]+\z' -and $script:serverFailureTokens -ccontains $text) { return $text }
    return ''
}

$exe = $null
$root = $null
$port = 0
$server = $null
$results = @()
$report = @()
$failure = $null
$failureToken = ''

# Eager first, then the deferred pair, then eager again: the paired launches
# are identical in every input except the mode.
$plan = @(
    @{ Launch = 1; Mode = 'eager' },
    @{ Launch = 2; Mode = 'deferred' },
    @{ Launch = 3; Mode = 'deferred' },
    @{ Launch = 4; Mode = 'eager' }
)

try {
    $script:stage = 'hosted-runner'
    if ($env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted') {
        throw 'ephemeral hosted runner required'
    }
    $script:stage = 'exe'
    $exe = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).Path

    # Interfaces are joined by name so a missing or renamed dot-source fails
    # here with its own stage instead of four anonymous arm failures. The
    # sampler comes first because the arm reads its census helpers.
    $script:stage = 'interface'
    . (Join-Path $PSScriptRoot 'ram-sample.ps1')
    . (Join-Path $PSScriptRoot 'ram-restore-evidence.ps1')
    . (Join-Path $PSScriptRoot 'ram-restore-arm.ps1')
    $script:tokenPattern = '\A(?:restore|ram)-arm: stage=[a-z0-9-]+ cause=[a-z_]+(?: sample=[1-3] sampler_line=(?:unknown|[0-9]{1,3}))?' +
        '(?: ' + $script:restoreGoToken + '| go_detail=(?:invalid|unreadable))?(?: cleanup=app_stop_failed)?\z'
    foreach ($name in 'Measure-RamTree', 'Get-RamPackageCensus', 'Get-RamLateDescendants', 'Read-RestoreValue',
            'Test-RestoreLedger', 'Test-RestoreLayout', 'Invoke-RestoreArm') {
        if (-not (Get-Command -Name $name -CommandType Function -ErrorAction SilentlyContinue)) {
            throw "missing function $name"
        }
    }
    $restoreScript = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\witness\ram-restore.mjs'))
    if (-not (Test-Path -LiteralPath $restoreScript -PathType Leaf)) { throw 'missing page server' }

    $script:stage = 'temp'
    if ([string]::IsNullOrWhiteSpace($env:RUNNER_TEMP)) { throw 'RUNNER_TEMP is not set' }
    $candidate = Join-Path $env:RUNNER_TEMP ('gormlin-ram-restore-' + [guid]::NewGuid().ToString('N'))
    $root = (New-Item -ItemType Directory -Path $candidate).FullName

    # One server for all four launches: it publishes Root/port.txt and scopes
    # /p/<launch>/<tab>, its GET/ACK ledger under arm-<launch>, and /stop.
    $script:stage = 'server-start'
    $startup = [Diagnostics.Stopwatch]::StartNew()
    $node = Get-Command -Name node -CommandType Application -ErrorAction Stop | Select-Object -First 1
    $psi = [Diagnostics.ProcessStartInfo]::new($node.Source)
    $psi.WorkingDirectory = $root
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.ArgumentList.Add($restoreScript)
    $psi.ArgumentList.Add($root)
    $server = [Diagnostics.Process]::Start($psi)
    [void]$server.StandardOutput.BaseStream.CopyToAsync([IO.Stream]::Null)
    [void]$server.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)

    $script:stage = 'server-port'
    $port = Wait-RestorePort -Root $root -Server $server -Clock $startup
    $script:stage = 'server-ready'
    if (-not (Test-RestoreListener -Port $port -Clock $startup) -or $server.HasExited -or
        $startup.ElapsedMilliseconds -ge 10000) { throw 'listener not ready within startup budget' }

    # Four isolated launches on one package and origin: eager, deferred,
    # deferred, eager, so each mode is measured twice with the same fixture.
    foreach ($entry in $plan) {
        $script:stage = ('arm-' + $entry.Launch)
        $median = Invoke-RestoreArm -ExePath $exe -Root $root -Port $port -Launch $entry.Launch -Mode $entry.Mode
        foreach ($field in 'Working', 'Commit', 'Renderers') {
            if ($null -eq $median -or $null -eq $median.PSObject.Properties[$field]) {
                throw "Invoke-RestoreArm returned no $field"
            }
        }
        $results += [pscustomobject]@{
            Launch = [int]$entry.Launch; Mode = [string]$entry.Mode
            Working = [long]$median.Working; Commit = [long]$median.Commit
            Renderers = [int]$median.Renderers
        }
        $report += ('launch={0} mode={1} working={2} commit={3} renderers={4}' -f `
            $entry.Launch, $entry.Mode, $median.Working, $median.Commit, $median.Renderers)
    }

    # Signed eager minus deferred, taken by mode identity rather than launch
    # order, so the sign of each delta means the same thing in both pairs.
    $script:stage = 'pairs'
    $pairs = @(
        @{ Name = '1-2'; Left = 1; Right = 2 },
        @{ Name = '4-3'; Left = 4; Right = 3 }
    )
    foreach ($pair in $pairs) {
        $left = @($results | Where-Object { $_.Launch -eq $pair.Left })[0]
        $right = @($results | Where-Object { $_.Launch -eq $pair.Right })[0]
        if ($null -eq $left -or $null -eq $right) { throw 'missing arm result for pair' }
        $report += ('pair={0} working={1} commit={2} renderers={3}' -f $pair.Name,
            (Format-Signed ($left.Working - $right.Working)),
            (Format-Signed ($left.Commit - $right.Commit)),
            (Format-Signed ([long]($left.Renderers - $right.Renderers))))
    }
} catch {
    $failure = $script:stage
    # Invoke-RestoreArm and the evidence readers throw fixed stage/cause
    # tokens; any other message may carry a path or page text and is dropped.
    if ($script:tokenPattern -and ([string]$_.Exception.Message) -cmatch $script:tokenPattern) { $failureToken = ' ' + $Matches[0] }
    Write-Output ('FAIL: stage={0}{1}' -f $failure, $failureToken)
} finally {
    $stopClock = [Diagnostics.Stopwatch]::StartNew()
    $teardown = ''
    try {
        try { $teardown = Stop-RestoreServer -Server $server -Port $port -Clock $stopClock }
        finally { if ($null -ne $server) { $server.Dispose() } }
    } catch { $teardown = 'server-stop' }

    # A first failure can mask a later count write failure. Only a clean stop
    # seals the atomic pair, even when an arm failed.
    $serverFailure = Read-RestoreServerFailure -Root $root
    $resets = $timeouts = 'unknown'
    if ($serverFailure -and -not $teardown) { $teardown = 'server-failure' }
    if ($null -ne $server -and $port -gt 0 -and -not $teardown) {
        try {
            $counts = Read-RestoreValue -Path (Join-Path $root 'bare-counts') -MaxBytes 33
            if ($counts -cmatch '\A(0|[1-9][0-9]{0,15}) (0|[1-9][0-9]{0,15})\z') {
                $resets = $Matches[1]
                $timeouts = $Matches[2]
            } else { throw 'bare counts invalid' }
        } catch { $teardown = 'server-bare-counts' }
    }

    # Only a clean server exit seals the ledgers. Recheck every launch before reporting.
    if (-not $failure -and -not $teardown) {
        $gets = @{ eager = [long]0; deferred = [long]0 }
        foreach ($entry in $plan) {
            if ($stopClock.ElapsedMilliseconds -ge 20000) { $teardown = 'teardown-timeout'; break }
            $dir = Join-Path $root ('arm-{0}' -f $entry.Launch)
            try {
                if (-not (Test-RestoreLedger -Dir $dir -Mode $entry.Mode -Step 3)) { throw 'ledger incomplete' }
                $count = Get-RestoreGetCount -Dir $dir
            } catch {
                $teardown = 'final-ledger-' + $entry.Launch
                break
            }
            $gets[[string]$entry.Mode] += $count
        }
        if (-not $teardown) { $report += ('get-total eager={0} deferred={1}' -f $gets.eager, $gets.deferred) }
    }
    if (-not $teardown -and $stopClock.ElapsedMilliseconds -ge 20000) { $teardown = 'teardown-timeout' }
    if ($teardown) {
        Write-Output ('FAIL: stage={0}' -f $teardown)
        if (-not $failure) { $failure = $teardown }
    }
}

# Report server diagnostics only after the sealed ledger checks or the primary failure.
if ($null -ne $server) { Write-Output ('server bare_resets={0} bare_timeouts={1}' -f $resets, $timeouts) }
if ($failure) {
    if ($serverFailure) { Write-Output ('FAIL: server {0}' -f $serverFailure) }
    exit 1
}
Write-Output $report
