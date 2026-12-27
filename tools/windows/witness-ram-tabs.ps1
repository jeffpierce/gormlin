# Arm D of contracts/ram-arms.md: one page server, six isolated launches
# (ABC then CBA) on the same extracted package, three RAM samples each.
# Prints only scalar arm medians and signed paired B-A / C-B deltas. When a
# step fails the named stage is the whole trail: raw logs, paths, URLs and
# error text stay out of CI output by contract. Stop the server in finally;
# leave the unique temp root to the ephemeral hosted runner, never upload it.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$ExePath)

$ErrorActionPreference = 'Stop'
$script:stage = 'start'

function Format-Signed([long]$Value) {
    if ($Value -gt 0) { return ('+' + $Value.ToString()) }
    return $Value.ToString()
}

# Request, exit wait and forced-stop wait each get at most 5s, sharing the
# 20s deadline with disposal and the final six bounded ACK reads.
function Get-RamStopWait($Clock) {
    return [int][Math]::Clamp((20000L - $Clock.ElapsedMilliseconds), 0L, 5000L)
}

# Orderly POST /stop first; force-kill only the node process this script started.
# Returns '' only when the server stopped on its own with exit code 0; a
# nonzero exit (a lost ACK write per ram-pages.mjs), an unreadable exit code, a
# forced kill or a kill that did not take are all named failures.
function Stop-RamServer($Server, [int]$Port, $Clock) {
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
            if ((Get-RamStopWait $Clock) -le 0) { throw 'stop deadline' }
            $request = $client.PostAsync(('http://127.0.0.1:{0}/stop' -f $Port), $null)
            if (-not $request.Wait((Get-RamStopWait $Clock))) { throw 'stop request timeout' }
            $response = $request.Result
            if ([int]$response.StatusCode -ne 200) { throw 'stop refused' }
        } catch { $problem = 'server-stop-request' }
        finally {
            if ($null -ne $response) { $response.Dispose() }
            if ($null -ne $client) { $client.Dispose() }
        }
        $null = $Server.WaitForExit((Get-RamStopWait $Clock))
    }
    if ($Server.HasExited) {
        if ($null -eq $Server.ExitCode) { $problem = 'server-exit-unknown' }
        elseif ([int]$Server.ExitCode -ne 0) { $problem = 'server-exit' }
    } else {
        $problem = 'server-forced'
        try { $Server.Kill() } catch { $problem = 'server-kill-failed' }
        if (-not $Server.WaitForExit((Get-RamStopWait $Clock))) { $problem = 'server-kill-failed' }
    }
    return $problem
}
# port.txt is written atomically once the listener is ready; require a valid
# decimal in range within the contract's 10s startup bound.
function Wait-RamPort([string]$Root, $Server, $Clock) {
    $portFile = Join-Path $Root 'port.txt'
    while ($Clock.ElapsedMilliseconds -lt 10000) {
        if ($Server.HasExited) { throw 'server exited before reporting a port' }
        if (Test-Path -LiteralPath $portFile) {
            $text = Read-RamArmText -Path $portFile -MaxBytes 5 -Stage port
            $port = 0
            if ($text -and [int]::TryParse($text.Trim(), [ref]$port) -and $port -ge 1 -and $port -le 65535) {
                return $port
            }
        }
        $remaining = 10000 - $Clock.ElapsedMilliseconds
        if ($remaining -le 0) { break }
        Start-Sleep -Milliseconds ([Math]::Min(100, [int]$remaining))
    }
    throw 'no valid port within 10 seconds'
}

# A bare TCP connect proves the listener answers before six 60s arms depend
# on it; it sends no HTTP request, so it consumes no page or ACK traffic.
function Test-RamListener([int]$Port, $Clock) {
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

$exe = $null
$root = $null
$port = 0
$server = $null
$results = @()
$report = @()
$failure = $null

try {
    $script:stage = 'hosted-runner'
    if ($env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted') {
        throw 'ephemeral hosted runner required'
    }
    $script:stage = 'exe'
    $exe = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).Path

    # Interfaces are joined by name so a missing or renamed dot-source fails
    # here with its own stage instead of six anonymous arm failures.
    $script:stage = 'interface'
    . (Join-Path $PSScriptRoot 'ram-sample.ps1')
    . (Join-Path $PSScriptRoot 'ram-arm.ps1')
    foreach ($name in 'Measure-RamTree', 'Get-RamPackageCensus', 'Get-RamLateDescendants', 'Read-RamArmText',
            'Read-RamArmAcks', 'Get-RamArmPlan', 'Invoke-RamArm') {
        if (-not (Get-Command -Name $name -CommandType Function -ErrorAction SilentlyContinue)) {
            throw "missing function $name"
        }
    }
    $pagesScript = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\witness\ram-pages.mjs'))
    if (-not (Test-Path -LiteralPath $pagesScript -PathType Leaf)) { throw 'missing page server' }

    $script:stage = 'temp'
    if ([string]::IsNullOrWhiteSpace($env:RUNNER_TEMP)) { throw 'RUNNER_TEMP is not set' }
    $candidate = Join-Path $env:RUNNER_TEMP ('gormlin-ram-tabs-' + [guid]::NewGuid().ToString('N'))
    $root = (New-Item -ItemType Directory -Path $candidate).FullName

    # One server for all six launches: it scopes /page/<launch>/<n>,
    # /ack/<launch>/<n> and acks-<launch>.txt by launch index, which is also
    # the Root the six arm roots and ACK gates live under.
    $script:stage = 'server-start'
    $startup = [Diagnostics.Stopwatch]::StartNew()
    $node = Get-Command -Name node -CommandType Application -ErrorAction Stop | Select-Object -First 1
    $psi = [Diagnostics.ProcessStartInfo]::new($node.Source)
    $psi.WorkingDirectory = $root
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.ArgumentList.Add($pagesScript)
    $psi.ArgumentList.Add($root)
    $server = [Diagnostics.Process]::Start($psi)
    [void]$server.StandardOutput.BaseStream.CopyToAsync([IO.Stream]::Null)
    [void]$server.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)

    $script:stage = 'server-port'
    $port = Wait-RamPort -Root $root -Server $server -Clock $startup
    $script:stage = 'server-ready'
    if (-not (Test-RamListener -Port $port -Clock $startup) -or $server.HasExited -or
        $startup.ElapsedMilliseconds -ge 10000) { throw 'listener not ready within startup budget' }

    # Six isolated launches on one package and origin: ABC then CBA, so each
    # arm is measured before and after its neighbour and B-A / C-B are the
    # only differences (six blank tabs, then six loaded pages).
    $plan = @(
        @{ Launch = 0; Arm = 'A' }, @{ Launch = 1; Arm = 'B' }, @{ Launch = 2; Arm = 'C' },
        @{ Launch = 3; Arm = 'C' }, @{ Launch = 4; Arm = 'B' }, @{ Launch = 5; Arm = 'A' }
    )
    foreach ($entry in $plan) {
        $script:stage = ('arm-' + $entry.Launch)
        $median = Invoke-RamArm -ExePath $exe -Root $root -Port $port -Launch $entry.Launch -Arm $entry.Arm
        foreach ($field in 'Working', 'Commit', 'Renderers') {
            if ($null -eq $median -or $null -eq $median.PSObject.Properties[$field]) {
                throw "Invoke-RamArm returned no $field"
            }
        }
        $results += [pscustomobject]@{
            Launch = [int]$entry.Launch; Arm = [string]$entry.Arm
            Working = [long]$median.Working; Commit = [long]$median.Commit
            Renderers = [int]$median.Renderers
        }
        $report += ('arm={0} name={1} working={2} commit={3} renderers={4}' -f `
            $entry.Launch, $entry.Arm, $median.Working, $median.Commit, $median.Renderers)
    }

    # Pairs are taken by arm identity, not launch order, so the sign of each
    # delta means the same thing in both triples.
    $script:stage = 'pairs'
    $pairs = @(
        @{ Triple = 1; Name = 'B-A'; Left = 1; Right = 0 },
        @{ Triple = 1; Name = 'C-B'; Left = 2; Right = 1 },
        @{ Triple = 2; Name = 'B-A'; Left = 4; Right = 5 },
        @{ Triple = 2; Name = 'C-B'; Left = 3; Right = 4 }
    )
    foreach ($pair in $pairs) {
        $left = @($results | Where-Object { $_.Launch -eq $pair.Left })[0]
        $right = @($results | Where-Object { $_.Launch -eq $pair.Right })[0]
        if ($null -eq $left -or $null -eq $right) { throw 'missing arm result for pair' }
        $report += ('triple={0} pair={1} working={2} commit={3} renderers={4}' -f `
            $pair.Triple, $pair.Name,
            (Format-Signed ($left.Working - $right.Working)),
            (Format-Signed ($left.Commit - $right.Commit)),
            (Format-Signed ([long]($left.Renderers - $right.Renderers))))
    }
} catch {
    $failure = $script:stage
    # ram-arm.ps1 throws only fixed stage/cause tokens ('ram-arm: stage=... cause=...');
    # any other message may carry a path or app text and is never printed.
    $token = ''
    if (([string]$_.Exception.Message) -match '^ram-arm: stage=[a-z_]+ cause=[a-z_]+( code=-?\d+)?$') { $token = ' ' + $Matches[0] }
    Write-Output ('FAIL: stage={0}{1}' -f $failure, $token)
} finally {
    $stopClock = [Diagnostics.Stopwatch]::StartNew()
    $teardown = ''
    try {
        try { $teardown = Stop-RamServer -Server $server -Port $port -Clock $stopClock }
        finally { if ($null -ne $server) { $server.Dispose() } }
    } catch { $teardown = 'server-stop' }

    # An ACK can land after its arm exits. Only a clean server exit seals all
    # six files. Sort without deduplication: every expected digit occurs once.
    if (-not $failure -and -not $teardown) {
        foreach ($entry in $plan) {
            if ($stopClock.ElapsedMilliseconds -ge 20000) { break }
            try {
                $path = Join-Path $root ('acks-{0}.txt' -f $entry.Launch)
                $actual = @(Read-RamArmAcks -Path $path)
                $expected = (Get-RamArmPlan -Port $port -Launch $entry.Launch -Arm $entry.Arm).Acks
                if ((($actual | Sort-Object) -join ',') -cne ($expected -join ',')) {
                    throw 'ACK mismatch'
                }
            } catch {
                $teardown = 'final-acks-' + $entry.Launch
                break
            }
        }
    }
    if ($stopClock.ElapsedMilliseconds -ge 20000) { $teardown = 'teardown-timeout' }
    if ($teardown) {
        Write-Output ('FAIL: stage={0}' -f $teardown)
        if (-not $failure) { $failure = $teardown }
    }
}

if ($failure) { exit 1 }
Write-Output $report
