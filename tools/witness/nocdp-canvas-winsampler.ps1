# Windows counterpart of nocdp-canvas-sampler.py: captures the witness Gormlin
# window of one process with PrintWindow (client area, full content) about every
# 100 ms, samples named points given as fractions of the client area, saves a PNG
# when the sampled colours change (at most 600), and copies new host log lines and
# harness marks into timeline.jsonl on this one Stopwatch clock. It never captures
# the screen, only this window. It stops when <OutDir>\sampler.stop exists.
param(
  [Parameter(Mandatory)][int]$ProcessId,
  [Parameter(Mandatory)][string]$OutDir,
  [Parameter(Mandatory)][string]$LogPath,
  [Parameter(Mandatory)][string]$MarksPath,
  [Parameter(Mandatory)][string]$PointsJson,
  [int]$MaxSeconds = 1500
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System; using System.Runtime.InteropServices;
public static class WitnessWin {
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint flags);
  [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr h, out RECT r);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
}
"@
$points = $PointsJson | ConvertFrom-Json
$hwnd = (Get-Process -Id $ProcessId).MainWindowHandle
if ($hwnd -eq [IntPtr]::Zero) { throw "process $ProcessId has no main window" }
$frames = Join-Path $OutDir 'frames'
New-Item -ItemType Directory -Force $frames | Out-Null
$timeline = [IO.StreamWriter]::new((Join-Path $OutDir 'timeline.jsonl'), $true)
$timeline.AutoFlush = $true
$stopFile = Join-Path $OutDir 'sampler.stop'
$keep = [regex]'"msg":"(?:cef\.page_canvas[^"]*|cef\.renderer[^"]*|cef\.close[^"]*|browser [^"]*)"'
function Read-New([string]$path, [ref]$offset) {
  if (-not (Test-Path -LiteralPath $path)) { return @() }
  $fs = [IO.FileStream]::new($path, 'Open', 'Read', 'ReadWrite, Delete')
  try {
    if ($fs.Length -lt $offset.Value) { $offset.Value = 0 }
    $fs.Seek($offset.Value, 'Begin') | Out-Null
    $buf = New-Object byte[] ($fs.Length - $offset.Value)
    $n = $fs.Read($buf, 0, $buf.Length)
    $text = [Text.Encoding]::UTF8.GetString($buf, 0, $n)
    $last = $text.LastIndexOf("`n")
    if ($last -lt 0) { return @() }
    $offset.Value += [Text.Encoding]::UTF8.GetByteCount($text.Substring(0, $last + 1))
    return $text.Substring(0, $last).Split("`n")
  } finally { $fs.Dispose() }
}
$logOffset = if (Test-Path -LiteralPath $LogPath) { (Get-Item -LiteralPath $LogPath).Length } else { 0 }
$marksOffset = 0
$sw = [Diagnostics.Stopwatch]::StartNew()
$n = 0; $saved = 0; $last = ''
$timeline.WriteLine((@{ kind = 'start'; t = 0; hwnd = [int64]$hwnd; points = $points } | ConvertTo-Json -Compress -Depth 4))
while ($sw.Elapsed.TotalSeconds -lt $MaxSeconds -and -not (Test-Path -LiteralPath $stopFile)) {
  $t = $sw.Elapsed.TotalSeconds
  $r = New-Object WitnessWin+RECT
  [void][WitnessWin]::GetClientRect($hwnd, [ref]$r)
  $w = $r.Right - $r.Left; $h = $r.Bottom - $r.Top
  if ($w -gt 0 -and $h -gt 0) {
    $bmp = New-Object Drawing.Bitmap $w, $h
    $g = [Drawing.Graphics]::FromImage($bmp)
    $dc = $g.GetHdc()
    $ok = [WitnessWin]::PrintWindow($hwnd, $dc, 3)
    $g.ReleaseHdc($dc); $g.Dispose()
    $px = [ordered]@{}
    foreach ($p in $points) {
      $c = $bmp.GetPixel([int][Math]::Min($w - 1, $p[1] * $w), [int][Math]::Min($h - 1, $p[2] * $h))
      $px[$p[0]] = '#{0:x2}{1:x2}{2:x2}' -f $c.R, $c.G, $c.B
    }
    $sig = ($px.Values -join ',')
    $row = [ordered]@{ kind = 'frame'; t = $t; n = $n; ok = $ok; size = "${w}x$h"; px = $px }
    if ($sig -ne $last -and $saved -lt 600) {
      $name = 'frame-{0:d5}.png' -f $n
      $bmp.Save((Join-Path $frames $name), [Drawing.Imaging.ImageFormat]::Png)
      $row.png = "frames/$name"; $saved++
    }
    $last = $sig; $n++
    $bmp.Dispose()
    $timeline.WriteLine(($row | ConvertTo-Json -Compress -Depth 4))
  }
  $seen = $sw.Elapsed.TotalSeconds
  foreach ($line in (Read-New $LogPath ([ref]$logOffset))) {
    if ($keep.IsMatch($line)) { $timeline.WriteLine('{"kind":"log","t":' + $seen + ',"rec":' + $line.TrimEnd("`r") + '}') }
  }
  foreach ($line in (Read-New $MarksPath ([ref]$marksOffset))) {
    if ($line.Trim()) { $timeline.WriteLine('{"kind":"mark","t":' + $seen + ',"m":' + $line.TrimEnd("`r") + '}') }
  }
  $sleep = 100 - [int](($sw.Elapsed.TotalSeconds - $t) * 1000)
  if ($sleep -gt 0) { Start-Sleep -Milliseconds $sleep }
}
$timeline.WriteLine((@{ kind = 'stop'; t = $sw.Elapsed.TotalSeconds; frames = $n; saved = $saved } | ConvertTo-Json -Compress))
$timeline.Dispose()
