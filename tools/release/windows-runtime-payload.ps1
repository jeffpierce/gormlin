function Get-RuntimeInventory([string]$Directory) {
    Assert-PlainPath $Directory
    if (-not (Test-Path -LiteralPath $Directory -PathType Container)) { throw "Runtime directory is missing: $Directory" }
    $root = [IO.Path]::GetFullPath($Directory).TrimEnd('\', '/')
    $queue = [Collections.Generic.Queue[string]]::new()
    $queue.Enqueue($root)
    $records = [Collections.Generic.List[string]]::new()
    while ($queue.Count) {
        foreach ($item in Get-ChildItem -LiteralPath $queue.Dequeue() -Force) {
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Runtime contains a reparse point: $($item.FullName)" }
            $relative = $item.FullName.Substring($root.Length + 1).Replace('\', '/')
            $name = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($relative))
            if ($item.PSIsContainer) { $records.Add("D|$name"); $queue.Enqueue($item.FullName) }
            else {
                $hash = (Get-FileHash -LiteralPath $item.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
                $records.Add("F|$name|$($item.Length)|$hash")
            }
        }
    }
    $records.Sort([StringComparer]::Ordinal)
    $algorithm = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [Text.Encoding]::UTF8.GetBytes([string]::Join("`n", $records))
        return ([BitConverter]::ToString($algorithm.ComputeHash($bytes))).Replace('-', '').ToLowerInvariant()
    } finally { $algorithm.Dispose() }
}

function Expand-RuntimeArchive([string]$Archive, [string]$Payload) {
    $zip = [IO.Compression.ZipFile]::OpenRead($Archive)
    try {
        $paths = [Collections.Generic.Dictionary[string, bool]]::new([StringComparer]::OrdinalIgnoreCase)
        foreach ($entry in $zip.Entries) {
            $name = $entry.FullName
            if (-not $name -or $name.Contains('\') -or $name.StartsWith('/') -or $name -match '[:\x00-\x1f<>"|?*]') { throw 'Unsafe Windows ZIP entry.' }
            $directory = $name.EndsWith('/')
            $clean = $name.TrimEnd('/')
            foreach ($segment in $clean.Split('/')) {
                if (-not $segment -or $segment -eq '.' -or $segment -eq '..' -or $segment -match '[. ]$' -or
                    $segment -match '^(?i:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)') { throw 'Ambiguous Windows ZIP entry.' }
            }
            if ($paths.ContainsKey($clean)) { throw 'Duplicate or case-colliding ZIP entry.' }
            $paths.Add($clean, $directory)
            $kind = ($entry.ExternalAttributes -shr 16) -band 0xF000
            if (($kind -ne 0 -and $kind -ne 0x8000 -and $kind -ne 0x4000) -or ($entry.ExternalAttributes -band 0x400)) {
                throw 'ZIP contains a link or unsupported file type.'
            }
            Assert-Contained (Join-Path $Payload $clean.Replace('/', '\')) $Payload | Out-Null
        }
        foreach ($name in $paths.Keys) {
            $parent = $name
            while ($parent.Contains('/')) {
                $parent = $parent.Substring(0, $parent.LastIndexOf('/'))
                if ($paths.ContainsKey($parent) -and -not $paths[$parent]) { throw 'ZIP file/directory collision.' }
            }
        }
    } finally { $zip.Dispose() }
    [IO.Compression.ZipFile]::ExtractToDirectory($Archive, $Payload)
}

function Assert-RuntimePayload([string]$Directory, [string]$ExpectedBuild, [string]$ExpectedPayload) {
    if (-not $ExpectedBuild -or $ExpectedBuild -match '[\r\n\x00]') { throw 'Runtime build identity is missing or invalid.' }
    # This layout is produced by package-windows.ps1; the exact archive hash
    # identifies the release-specific CEF pin, not today's repository pin.
    # Its explicit CefPinPath may be outside the copied CEF tree, so a .pin
    # file is hashed when present but is not an unconditional runtime file.
    $required = @('gormlin.exe', 'cef/libcef.dll', 'cef/chrome_elf.dll', 'cef/icudtl.dat',
        'cef/resources.pak', 'LICENSE.txt', 'licenses/cef/LICENSE.txt', 'licenses/cef/CREDITS.html')
    $digest = Get-RuntimeInventory $Directory
    if ($ExpectedPayload -and $digest -ine $ExpectedPayload) { throw 'Runtime content differs from the qualified payload; refusing to execute it.' }
    foreach ($name in $required) {
        $file = Join-Path $Directory $name.Replace('/', '\')
        if (-not (Test-Path -LiteralPath $file -PathType Leaf) -or (Get-Item -LiteralPath $file).Length -eq 0) {
            throw "Runtime is missing required nonempty file: $name"
        }
    }
    $locales = Join-Path $Directory 'cef\locales'
    if (-not (Test-Path -LiteralPath $locales -PathType Container) -or
        @(Get-ChildItem -LiteralPath $locales -Filter '*.pak' -File | Where-Object Length -gt 0).Count -eq 0) { throw 'Runtime has no CEF locale resources.' }
    $exe = Join-Path $Directory 'gormlin.exe'
    $global:LASTEXITCODE = $null
    # Keep synchronous child/output ownership. No timeout or detached cleanup:
    # the version-only entrypoint completes before this directory can be moved.
    $reported = @(& $exe '--version' | Write-Output)
    if ($null -eq $global:LASTEXITCODE -or $global:LASTEXITCODE -ne 0 -or $reported.Count -ne 1 -or
        $reported[0] -cne "gormlin version $ExpectedBuild") { throw "Runtime does not report the exact requested build: $ExpectedBuild" }
    if ((Get-RuntimeInventory $Directory) -cne $digest) { throw 'Runtime content changed during version validation.' }
    return [ordered]@{ payloadSha256 = $digest; executableSha256 = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant() }
}

function Confirm-RuntimeTarget($Target, [switch]$Legacy) {
    if (-not $Target -or $Target.version -isnot [string] -or $Target.buildVersion -isnot [string] -or
        ($Target.executable -and $Target.executable -cne 'gormlin.exe') -or
        (-not $Legacy -and $Target.executable -cne 'gormlin.exe')) { throw 'Invalid Windows runtime target.' }
    $directory = Resolve-VersionPath $Target.version
    if (-not $Legacy -and $Target.payloadSha256 -notmatch '^[a-fA-F0-9]{64}$') { throw 'Runtime payload identity is missing.' }
    $expected = $(if ($Legacy) { $null } else { $Target.payloadSha256 })
    $observed = Assert-RuntimePayload $directory $Target.buildVersion $expected
    if (-not $Legacy) {
        foreach ($field in @('payloadSha256', 'executableSha256')) {
            if ($Target.$field -notmatch '^[a-fA-F0-9]{64}$' -or $Target.$field -ine $observed[$field]) { throw "Published runtime identity mismatch: $($Target.version) ($field)" }
        }
        if ($null -ne $Target.artifactSha256 -and $Target.artifactSha256 -notmatch '^[a-fA-F0-9]{64}$') { throw 'Invalid artifact identity in runtime target.' }
    }
    return [ordered]@{ version = $Target.version; buildVersion = $Target.buildVersion; executable = 'gormlin.exe';
        artifactSha256 = $(if ($Legacy) { $null } else { $Target.artifactSha256 });
        payloadSha256 = $observed.payloadSha256; executableSha256 = $observed.executableSha256 }
}
