function Read-RuntimeSelection {
    $current = Read-RuntimeJson (Join-Path $script:Root 'current.json')
    if (-not $current) {
        if (Test-Path -LiteralPath (Join-Path $script:Root 'previous.json')) { throw 'Current selection is missing but predecessor metadata exists; preserving uncertain state.' }
        $state = 'none'
        if (@(Get-ChildItem -LiteralPath (Join-Path $script:Root 'versions') -Force).Count) { $state = 'unknown' }
        return [pscustomobject]@{ target = $null; previous = $null; previousState = $state; document = $null; legacy = $true }
    }
    if ($current.schema -notin @(1, 2)) { throw 'Unsupported runtime selection schema.' }
    $legacy = $current.schema -eq 1
    if (-not $legacy -and ($current.selectionId -notmatch '^[a-f0-9]{32}$' -or
        $current.operation -notin @('install', 'rollback') -or $current.projectionPending -isnot [bool] -or
        -not $current.PSObject.Properties['previous'])) { throw 'Invalid runtime selection transaction metadata.' }
    $target = Confirm-RuntimeTarget $current -Legacy:$legacy
    $previous = $null
    $state = 'unknown'
    if ($legacy) {
        $old = Read-RuntimeJson (Join-Path $script:Root 'previous.json')
        if ($old) {
            if ($old.schema -ne 1) { throw 'Unknown legacy predecessor schema; preserving metadata.' }
            $candidate = Confirm-RuntimeTarget $old -Legacy
            if ($candidate.version -ieq $target.version -and $candidate.payloadSha256 -cne $target.payloadSha256) { throw 'Conflicting legacy pointers to the same version.' }
            if ($candidate.version -ine $target.version) { $previous = $candidate; $state = 'available' }
        }
    } else {
        $state = $current.previousState
        if ($state -notin @('none', 'unknown', 'available')) { throw 'Invalid predecessor state.' }
        if ($state -eq 'available') {
            $previous = Confirm-RuntimeTarget $current.previous
            if ($previous.version -ieq $target.version) { throw 'Current and previous runtime must be distinct.' }
        } elseif ($null -ne $current.previous) { throw 'Unexpected predecessor in runtime selection.' }
    }
    return [pscustomobject]@{ target = $target; previous = $previous; previousState = $state;
        document = $current; legacy = $legacy }
}

function New-RuntimeSelection($Target, $Previous, [string]$PreviousState, [string]$Operation) {
    $document = [ordered]@{ schema = 2; selectionId = [Guid]::NewGuid().ToString('N'); operation = $Operation;
        projectionPending = $true }
    foreach ($field in $Target.Keys) { $document[$field] = $Target[$field] }
    $document.previousState = $PreviousState
    $document.previous = $Previous
    return $document
}

function Complete-RuntimeProjection($Document) {
    $projection = [ordered]@{ schema = 1; selectionId = $Document.selectionId; previousState = $Document.previousState }
    if ($null -ne $Document.previous) {
        foreach ($field in @('version', 'buildVersion', 'executable', 'artifactSha256', 'payloadSha256', 'executableSha256')) {
            $projection[$field] = $Document.previous.$field
        }
    } else { $projection.version = $null }
    try {
        Write-RuntimeJson (Join-Path $script:Root 'previous.json') $projection
        # Until this authoritative marker clears, a bare rollback retry repairs
        # its committed selection rather than toggling back to the other version.
        $Document.projectionPending = $false
        Write-RuntimeJson (Join-Path $script:Root 'current.json') $Document
    } catch {
        throw "Selection is committed: current=$($Document.version). Compatibility completion failed. Retry the exact target (rollback: --rollback-runtime=$($Document.version)). Cause: $($_.Exception.Message)"
    }
}

function Publish-RuntimeSelection($Document) {
    $path = Join-Path $script:Root 'current.json'
    try { Write-RuntimeJson $path $Document }
    catch {
        $observed = $null
        try { $observed = Read-RuntimeJson $path } catch { }
        if ($observed -and $observed.selectionId -eq $Document.selectionId) {
            throw "Selection committed with completion uncertain: current=$($Document.version). Retry this exact target."
        }
        throw "Selection commit failed; payloads preserved. Inspect current.json before retry if its outcome is uncertain. Cause: $($_.Exception.Message)"
    }
    Write-Output "selection=committed current=$($Document.version) previous=$($Document.previous.version) operation=$($Document.operation)"
    Complete-RuntimeProjection $Document
}

function Invoke-RuntimeRollback($Selection, [string]$RequestedVersion) {
    if (-not $Selection -or -not $Selection.target) { throw 'No current runtime is installed.' }
    $current = $Selection.target
    if ($RequestedVersion) { Resolve-VersionPath $RequestedVersion | Out-Null }
    if (-not $Selection.legacy -and $Selection.document.projectionPending) {
        Complete-RuntimeProjection $Selection.document
        if (-not $RequestedVersion -and $Selection.document.operation -eq 'rollback') {
            Write-Output "rollback=completed-interrupted-selection current=$($current.version); repeat bare rollback only for a new deliberate swap"
            return
        }
    }
    if ($RequestedVersion -and $RequestedVersion -ceq $current.version) {
        if ($Selection.legacy) {
            Publish-RuntimeSelection (New-RuntimeSelection $current $Selection.previous $Selection.previousState 'rollback')
        } else { Complete-RuntimeProjection $Selection.document }
        Write-Output "rollback=already-selected current=$($current.version)"
        return
    }
    if ($Selection.previousState -ne 'available') { throw "No qualified previous runtime is available (state=$($Selection.previousState))." }
    $previous = $Selection.previous
    if ($RequestedVersion -and $RequestedVersion -cne $previous.version) { throw 'Requested rollback target is neither current nor retained predecessor; no selection changed.' }
    Write-Output "rollback-target=$($previous.version) idempotent-retry=--rollback-runtime=$($previous.version)"
    Publish-RuntimeSelection (New-RuntimeSelection $previous $current 'available' 'rollback')
    Write-Output "rollback=complete current=$($previous.version)"
}
