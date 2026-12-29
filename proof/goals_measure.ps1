$ErrorActionPreference='Stop'
$temp=$env:RUNNER_TEMP
New-Item -ItemType Directory "$temp/out" | Out-Null
foreach ($side in 'main','branch') {
  $port=if ($side -eq "main") {24763} else {24764}
  $exe="$temp/src-$side/dist/ci/gormlin.exe"
  $info=[Diagnostics.ProcessStartInfo]::new($exe)
  $info.WorkingDirectory=Split-Path -Parent $exe
  $info.UseShellExecute=$false
  $info.Environment['GOAL_PROOF']="$temp/out/$side-io.txt"
  foreach ($arg in @('--data-root',"$temp/$side",'--log-level=info','--heap-profile-threshold-mib=0','--cpu-profile-threshold-cores=0',"--remote-listen=127.0.0.1:$port",'--debug=bridge','--exit-after-seconds=440')) { $info.ArgumentList.Add($arg) }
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
  node proof/walk.mjs $side $p.Id $port | Tee-Object -FilePath "$temp/out/$side-sends.txt"
  if ($LASTEXITCODE) {Write-Warning "walk failed $side"}
  if (!$p.HasExited) {$p.Kill($true);$p.WaitForExit()}
  Get-Content "$temp/out/$side-io.txt"
  Get-ChildItem "$temp/old/jobs/goal" -File -Filter '*.history' | ForEach-Object {
     $now=Get-Item "$temp/$side/jobs/goal/$($_.Name)"
     $body=(Get-Content -Raw "$temp/$side/jobs/goal/$($_.BaseName).json" | ConvertFrom-Json).body
     $snap=@(Get-Content $now.FullName | ConvertFrom-Json | Where-Object {$_.l -eq 'accounting'})
     "fixture $($_.Name) state=$($body.state) before=$($_.Length) after=$($now.Length) snapshots=$($snap.Count) accounting=$($snap.r.state)"
  } | Tee-Object -FilePath "$temp/out/$side-legacy.txt"
  Get-ChildItem "$temp/$side/jobs/goal" -File -Filter '*.history' | Sort-Object Length -Descending | Select-Object -First 3 Name,Length | Format-Table | Out-String | Tee-Object -FilePath "$temp/out/$side-files.txt"
  Get-ChildItem "$temp/$side" -Recurse -File -Filter '*.jsonl' | Where-Object {$_.Name -like '*gormlin*'} | Select-String -SimpleMatch 'goal cache built','goal usage records loaded','goal usage observer starting','goal child usage attribution recovery finished','goal attribution index built' | ForEach-Object {$_.Line} | Tee-Object -FilePath "$temp/out/$side-start.txt"
}


