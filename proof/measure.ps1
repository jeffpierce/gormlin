$ErrorActionPreference='Stop'
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class IoRead {
    [DllImport("kernel32.dll")] public static extern bool GetProcessIoCounters(IntPtr p, [Out] ulong[] counters);
}
'@
$temp=$env:RUNNER_TEMP
New-Item -ItemType Directory "$temp/out" | Out-Null
foreach ($pass in 'cold','warm','empty') {
foreach ($side in 'main','branch') {
  $profileRoot=if($pass -eq "empty"){"$temp/$side-empty"}else{"$temp/$side"}
  $exe="$temp/src-$side/dist/ci/gormlin.exe"
  $info=[Diagnostics.ProcessStartInfo]::new($exe)
  $info.WorkingDirectory=Split-Path -Parent $exe
  $info.UseShellExecute=$false
  foreach ($arg in @('--data-root',$profileRoot,'--log-level=info','--heap-profile-threshold-mib=0','--cpu-profile-threshold-cores=0','--exit-after-seconds=185')) { $info.ArgumentList.Add($arg) }
  $p=[Diagnostics.Process]::Start($info)
  $clock=[Diagnostics.Stopwatch]::StartNew()
  $private=[long]0
  while ($clock.ElapsedMilliseconds -lt 180000) {
    if ($p.WaitForExit([int][Math]::Min([long]100,[Math]::Max([long]0,180000-$clock.ElapsedMilliseconds)))) { throw "early exit: $side $($p.ExitCode)" }
    $p.Refresh()
    $private=[Math]::Max($private,$p.PrivateMemorySize64)
  }
  $p=Get-Process -Id $p.Id
  $io=[UInt64[]]::new(6)
  if (![IoRead]::GetProcessIoCounters($p.Handle,$io)) {throw "io"}
  $result=[ordered]@{revision=$side;pass=$pass;pid=$p.Id;time_ms=$clock.ElapsedMilliseconds;working_peak=$p.PeakWorkingSet64;private_peak_commit=$p.PeakPagedMemorySize64;private_sampled_peak=$private;working_180s=$p.WorkingSet64;private_180s=$p.PrivateMemorySize64;read_bytes=$io[3]}
  $result | ConvertTo-Json | Tee-Object -FilePath "$temp/out/$side-$pass-process.json"
  if (!$p.WaitForExit(30000)) {$p.Kill($true)}
  Get-ChildItem "$profileRoot/usage" -File | Select-Object Name,Length | Format-Table | Out-String | Tee-Object -FilePath "$temp/out/$side-$pass-files.txt"
  Get-ChildItem $profileRoot -Recurse -File -Filter '*.jsonl' | Where-Object {$_.Name -like '*gormlin*'} | Select-String -SimpleMatch 'usage: log loaded','usage: session evidence seeded','usage: month sums','goals-interrupted' | ForEach-Object {$_.Line} | Tee-Object -FilePath "$temp/out/$side-$pass-start.txt"
}

}
