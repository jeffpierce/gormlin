# Observe kernel access tokens out-of-process, not just CEF settings.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$ExePath, [Parameter(Mandatory)][string]$EvidencePath)

$ErrorActionPreference = 'Stop'
$exe = (Resolve-Path -LiteralPath $ExePath).Path
$evidence = [IO.Path]::GetFullPath($EvidencePath)
New-Item -ItemType Directory -Path $evidence -Force | Out-Null
$profile = Join-Path $evidence ('profile-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $profile | Out-Null
'{"Onboarding":"skipped"}' | Set-Content -LiteralPath (Join-Path $profile 'gormlin.json') -Encoding utf8
$eventLog = Join-Path $profile 'logs/gormlin.log.jsonl'
$previousCef = $env:GORMLIN_CEF_DIR
$previousTrace = $env:GORMLIN_CEF_BOOT_WITNESS

if (-not ('GormlinSandboxToken' -as [type])) {
Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;

public static class GormlinSandboxToken {
    [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr OpenProcess(uint access, bool inherit, uint pid);
    [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr handle);
    [DllImport("advapi32.dll", SetLastError=true)] static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
    [DllImport("advapi32.dll", SetLastError=true)] static extern bool GetTokenInformation(IntPtr token, int kind, IntPtr buffer, int size, out int written);
    [DllImport("advapi32.dll")] static extern bool IsTokenRestricted(IntPtr token);
    [DllImport("advapi32.dll")] static extern IntPtr GetSidSubAuthorityCount(IntPtr sid);
    [DllImport("advapi32.dll")] static extern IntPtr GetSidSubAuthority(IntPtr sid, uint index);

    public static int[] Read(uint pid) {
        IntPtr process = IntPtr.Zero, token = IntPtr.Zero, buffer = IntPtr.Zero;
        try {
            process = OpenProcess(0x1000, false, pid); // PROCESS_QUERY_LIMITED_INFORMATION
            if (process == IntPtr.Zero || !OpenProcessToken(process, 8, out token))
                throw new Win32Exception(Marshal.GetLastWin32Error());
            int capacity, written;
            GetTokenInformation(token, 25, IntPtr.Zero, 0, out capacity); // TokenIntegrityLevel
            if (capacity <= 0 || capacity > 4096) throw new Win32Exception(Marshal.GetLastWin32Error());
            buffer = Marshal.AllocHGlobal(capacity);
            if (!GetTokenInformation(token, 25, buffer, capacity, out written))
                throw new Win32Exception(Marshal.GetLastWin32Error());
            IntPtr sid = Marshal.ReadIntPtr(buffer);
            uint index = (uint)(Marshal.ReadByte(GetSidSubAuthorityCount(sid)) - 1);
            int integrity = Marshal.ReadInt32(GetSidSubAuthority(sid, index));
            if (!GetTokenInformation(token, 29, buffer, capacity, out written)) // TokenIsAppContainer
                throw new Win32Exception(Marshal.GetLastWin32Error());
            return new int[] { integrity, IsTokenRestricted(token) ? 1 : 0, Marshal.ReadInt32(buffer) };
        } finally {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
            if (token != IntPtr.Zero) CloseHandle(token);
            if (process != IntPtr.Zero) CloseHandle(process);
        }
    }
}
'@
}

# Collect bounded process evidence even when Home never commits. The
# positive gate still reads fresh tokens after the page commits.
function Record-ChildSnapshot([int]$BrokerId) {
    foreach ($child in Get-CimInstance Win32_Process -Filter "ParentProcessId = $BrokerId") {
        if ($child.Name -ine [IO.Path]::GetFileName($exe)) { continue }
        $kind = 'unknown'
        if ($child.CommandLine -match '(?:^|\s)"?--type=([^"\s]+)') { $kind = $Matches[1] }
        $row = [ordered]@{time=[DateTimeOffset]::UtcNow.ToString('o'); pid=$child.ProcessId; role=$kind;
            has_no_sandbox=($child.CommandLine -match '(?:^|\s)"?--no-sandbox(?:["\s]|$)')}
        foreach ($switch in @{ service_sandbox_type = 'service-sandbox-type'; utility_sub_type = 'utility-sub-type' }.GetEnumerator()) {
            if ($child.CommandLine -match ('(?:^|\s)"?--{0}=([^"\s]+)' -f $switch.Value)) {
                $row[$switch.Key] = $Matches[1]
            }
        }
        $row.has_log_switch = $child.CommandLine -match '(?:^|\s)"?--log-file='
        # An external witness distinguishes failed DLL loading from a child
        # that loaded both DLLs but never got to a renderer callback.
        try {
            $childProcess = Get-Process -Id $child.ProcessId -ErrorAction Stop
            $seenNames = @($childProcess.Modules | ForEach-Object { $_.ModuleName })
            $row.client_dll_loaded = $seenNames -icontains ([IO.Path]::GetFileNameWithoutExtension($exe) + '.dll')
            $row.libcef_loaded = $seenNames -icontains 'libcef.dll'
            $row.go_client_dll_loaded = $seenNames -icontains 'gormlin-go.dll'
        } catch {
            $row.module_query_error = $_.Exception.Message
        }
        try {
            $token = [GormlinSandboxToken]::Read([uint32]$child.ProcessId)
            $row.integrity = $token[0]
            $row.restricted = [bool]$token[1]
            $row.appcontainer = [bool]$token[2]
        } catch {
            $row.read_error = $_.Exception.Message
        }
        ConvertTo-Json -InputObject $row -Compress | Add-Content -LiteralPath (Join-Path $evidence 'child-snapshots.jsonl') -Encoding utf8
    }
}

# Negative policy witnesses run only against this build's extracted package.
# No pages, scripts or user profiles are involved. Require our refusal, not
# merely any nonzero exit from Windows or Chromium.
function Assert-StartupRefused([string]$Name, [string[]]$Arguments, [string]$Cause, [int]$Code = 77) {
    $errFile = Join-Path $evidence "$Name.stderr.log"
    $child = Start-Process -FilePath $exe -ArgumentList $Arguments -WorkingDirectory (Split-Path -Parent $exe) `
        -RedirectStandardOutput (Join-Path $evidence "$Name.stdout.log") -RedirectStandardError $errFile -PassThru
    try {
        if (-not $child.WaitForExit(10000)) { throw "$Name did not settle within 10 seconds" }
        $receipt = @(Select-String -LiteralPath $errFile -Pattern ('^CEF_SANDBOX\|(?:host|helper)\|outcome=refused\|.*\|cause={0}\|' -f $Cause))
        if ($child.ExitCode -ne $Code -or $receipt.Count -ne 1) {
            throw "$Name did not produce one $Cause refusal with exit $Code (exit=$($child.ExitCode), receipts=$($receipt.Count))"
        }
        Write-Host "PASS: $Name -> $Code / $Cause"
    } finally {
        if (-not $child.HasExited) { & taskkill.exe /PID $child.Id /T /F | Out-Host }
        $child.Dispose()
    }
}

function Read-Receipts {
    if (Test-Path -LiteralPath $eventLog) {
        foreach ($line in Get-Content -LiteralPath $eventLog) {
            try { $line | ConvertFrom-Json -ErrorAction Stop } catch { # concurrent tail may be incomplete
            }
        }
    }
}

$proc = $null
try {
    # Never use a runtime override: this is a test of the extracted ZIP.
    Remove-Item Env:GORMLIN_CEF_DIR -ErrorAction SilentlyContinue
    $env:GORMLIN_CEF_BOOT_WITNESS = "1"
    Assert-StartupRefused -Name manual-renderer -Arguments @('--type=renderer') -Cause target_services_missing
    Assert-StartupRefused -Name sandbox-disabled -Arguments @('--type=renderer','--no-sandbox') -Cause sandbox_disabled_by_switch
    Assert-StartupRefused -Name duplicate-type -Arguments @('--type=utility','--type=renderer') -Cause ambiguous_switches
    $goHost = Join-Path (Split-Path -Parent $exe) 'cef/gormlin-go.dll'
    $savedHost = "$goHost.witness-backup"
    Move-Item -LiteralPath $goHost -Destination $savedHost
    try {
        Assert-StartupRefused -Name missing-go-host -Arguments @('--version') -Cause host_dll_missing -Code 70
        $earlyLog = Join-Path $env:LOCALAPPDATA 'Gormlin/windows-bootstrap.log'
        if (-not (Select-String -LiteralPath $earlyLog -Pattern 'outcome=refused\|stage=open_go_host\|cause=host_dll_missing\|')) {
            throw 'The missing-host refusal was not retained in the GUI startup log'
        }
        Copy-Item -LiteralPath $earlyLog -Destination (Join-Path $evidence 'windows-bootstrap.log')
    } finally {
        Move-Item -LiteralPath $savedHost -Destination $goHost
    }
    $argv = @(('--data-root="{0}"' -f $profile), '--autorun-stage=browser', '--no-activation-registration',
        '--log-level=info', '--exit-after-seconds=120')
    $launch = @{ FilePath = $exe; ArgumentList = $argv; WorkingDirectory = (Split-Path -Parent $exe);
        RedirectStandardOutput = (Join-Path $evidence 'stdout.log'); RedirectStandardError = (Join-Path $evidence 'stderr.log');
        PassThru = $true }
    $proc = Start-Process @launch
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $opened = $false
    $nextSample = 0
    do {
        if ($proc.HasExited) { throw "Packaged host exited before the page witness: $($proc.ExitCode)" }
        if ($timer.Elapsed.TotalSeconds -ge $nextSample) {
            Record-ChildSnapshot $proc.Id
            $nextSample = $timer.Elapsed.TotalSeconds + 4
        }
        $rows = @(Read-Receipts)
        $bootstrap = @($rows | Where-Object {
            $_.msg -ceq 'cef.host.start' -and $_.platform -ceq 'windows' -and $_.sandbox_enabled -eq $true -and $_.startup_complete -eq $true
        })
        $page = @($rows | Where-Object {
            $_.msg -ceq 'browser history address observed' -and $_.target_url -match '^gormlin://home(?:/|$)'
        })
        if ($bootstrap.Count -eq 1 -and $page.Count -gt 0) { $opened = $true; break }
        Start-Sleep -Milliseconds 500
    } while ($timer.Elapsed.TotalSeconds -lt 80)
    if (-not $opened) { throw 'No successful packaged sandbox receipt and committed built-in Home address were observed' }

    $broker = [GormlinSandboxToken]::Read([uint32]$proc.Id)
    if ($broker[0] -lt 0x2000) { throw "Expected a normal broker token, got integrity $($broker[0])" }
    $seen = 0
    $rendererIds = @()
    foreach ($child in Get-CimInstance Win32_Process -Filter "ParentProcessId = $($proc.Id)") {
        if ($child.CommandLine -notmatch '(?:^|\s)"?--type=(renderer|gpu-process|utility)(?:["\s]|$)') { continue }
        $role = $Matches[1]
        if ($child.ExecutablePath -ine $exe) {
            throw "CEF child $($child.ProcessId) did not launch the packaged executable"
        }
        $kind = ''
        if ($child.CommandLine -match '(?:^|\s)"?--service-sandbox-type=([^"\s]+)') { $kind = $Matches[1] }
        $token = [GormlinSandboxToken]::Read([uint32]$child.ProcessId)
        $row = [ordered]@{ broker_pid = $proc.Id; broker_integrity = $broker[0]; pid = $child.ProcessId;
            process_type = $role; service_sandbox_type = $kind; integrity = $token[0];
            restricted = [bool]$token[1]; appcontainer = [bool]$token[2] }
        $encoded = ConvertTo-Json -InputObject $row -Compress
        Add-Content -LiteralPath (Join-Path $evidence 'tokens.jsonl') -Value $encoded -Encoding utf8
        Write-Host "CEF sandbox kernel token: $encoded"
        $allowedUnsandboxed = $role -eq 'utility' -and $kind -ceq 'none'
        if (-not $allowedUnsandboxed -and ($token[0] -gt 0x1000 -or ($token[1] -eq 0 -and $token[2] -eq 0))) {
            throw "$role $($child.ProcessId) does not have a Low/Untrusted restricted or AppContainer token"
        }
        if ($role -eq 'renderer') {
            $modules = @((Get-Process -Id $child.ProcessId -ErrorAction Stop).Modules | ForEach-Object { $_.ModuleName })
            if (($modules -inotcontains 'libcef.dll') -or ($modules -icontains 'gormlin-go.dll')) {
                throw "Renderer $($child.ProcessId) must map libcef without the privileged Go DLL"
            }
            $rendererIds += $child.ProcessId
            $seen++
        }
    }
    if ($seen -eq 0) { throw 'No live renderer child token was witnessed' }
    $cefLog = Join-Path $profile 'logs/cef.log'
    $receipts = @(Select-String -LiteralPath $cefLog -Pattern 'CEF_SANDBOX\|helper\|outcome=entered\|.*\|type=renderer\|')
    $matched = @($rendererIds | Where-Object {
        $rendererId = $_
        @($receipts | Where-Object { $_.Line -match ('\|pid={0}\|' -f $rendererId) }).Count -gt 0
    })
    if ($matched.Count -eq 0) {
        throw 'No admitted renderer receipt in cef.log matched a renderer observed by the kernel token witness'
    }
    Write-Host "PASS: $($matched.Count) live renderer receipt(s) survived in cef.log via the inherited handle"
    Write-Host "PASS: packaged app committed Home; $seen renderer child token(s) were Low/Untrusted and restricted or AppContainer"
} finally {
    $env:GORMLIN_CEF_DIR = $previousCef
    $env:GORMLIN_CEF_BOOT_WITNESS = $previousTrace
    if ($null -ne $proc -and -not $proc.HasExited) {
        if ($proc.CloseMainWindow()) { [void]$proc.WaitForExit(8000) }
        if (-not $proc.HasExited) { & taskkill.exe /PID $proc.Id /T /F | Out-Host }
    }
    $logs = @{ 'gormlin.log.jsonl' = 'app.log.jsonl'; 'cef.log' = 'cef.log'; 'crash-output.txt' = 'crash-output.log' }
    foreach ($entry in $logs.GetEnumerator()) {
        $source = Join-Path (Join-Path $profile 'logs') $entry.Key
        if (Test-Path -LiteralPath $source) {
            Copy-Item -LiteralPath $source -Destination (Join-Path $evidence $entry.Value) -Force
        }
    }
}
