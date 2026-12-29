$ErrorActionPreference='Stop'
$temp=$env:RUNNER_TEMP
New-Item -ItemType Directory "$temp/out" | Out-Null
foreach ($side in 'main','branch') {
  $exe="$temp/src-$side/dist/ci/gormlin.exe"
  $info=[Diagnostics.ProcessStartInfo]::new($exe)
  $info.WorkingDirectory=Split-Path -Parent $exe
  $info.UseShellExecute=$false
  foreach ($arg in @('--data-root',"$temp/$side",'--log-level=info','--heap-profile-threshold-mib=0','--cpu-profile-threshold-cores=0','--exit-after-seconds=185')) { $info.ArgumentList.Add($arg) }
  $p=[Diagnostics.Process]::Start($info)
  $clock=[Diagnostics.Stopwatch]::StartNew()
  $private=[long]0
  while ($clock.ElapsedMilliseconds -lt 180000) {
    if ($p.WaitForExit([int][Math]::Min([long]100,[Math]::Max([long]0,180000-$clock.ElapsedMilliseconds)))) { throw "early exit: $side $($p.ExitCode)" }
    $p.Refresh()
    $private=[Math]::Max($private,$p.PrivateMemorySize64)
  }
  $p=Get-Process -Id $p.Id
  $result=[ordered]@{revision=$side;pid=$p.Id;time_ms=$clock.ElapsedMilliseconds;working_peak=$p.PeakWorkingSet64;private_peak_commit=$p.PeakPagedMemorySize64;private_sampled_peak=$private;working_180s=$p.WorkingSet64;private_180s=$p.PrivateMemorySize64}
  $result | ConvertTo-Json | Tee-Object -FilePath "$temp/out/$side-process.json"
  if (!$p.WaitForExit(30000)) {$p.Kill($true)}
  Get-ChildItem "$temp/$side/jobs/goal" -File -Filter '*.history' | Sort-Object Length -Descending | Select-Object -First 3 Name,Length | Format-Table | Out-String | Tee-Object -FilePath "$temp/out/$side-files.txt"
  Get-ChildItem "$temp/$side" -Recurse -File -Filter '*.jsonl' | Where-Object {$_.Name -like '*gormlin*'} | Select-String -SimpleMatch 'goal cache built','goal usage records loaded','goal usage observer starting','goal child usage attribution recovery finished','goal attribution index built' | ForEach-Object {$_.Line} | Tee-Object -FilePath "$temp/out/$side-start.txt"
}

