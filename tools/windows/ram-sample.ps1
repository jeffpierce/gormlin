# RAM tree sampling for the six-launch RAM witness (contract: ram-arms, arm B).
# Dot-source this file, then call Measure-RamTree <root pid>. It returns exactly
# one object - Working, Commit, Renderers, Members - and writes nothing else.
# Whenever the identity of the measured tree cannot be proven it throws instead
# of returning a number: a guessed byte count would let two different process
# trees be compared as if they were the same tree.

$script:RamSampleMemberLimit = 128
$script:RamSampleQuerySeconds = 8

# One Win32_Process snapshot expanded from the root through parent links, root
# first. A pid that shows up twice in a single snapshot was reused while the
# query ran, so the whole snapshot is refused rather than half-trusted.
function Get-RamTreeClosure {
    param([Parameter(Mandatory)][int]$RootId)

    $rows = @(Get-CimInstance -ClassName Win32_Process -OperationTimeoutSec $script:RamSampleQuerySeconds)
    if ($rows.Count -eq 0) { throw 'ram-sample: Win32_Process returned no rows' }
    $byId = @{}
    $childrenOf = @{}
    foreach ($row in $rows) {
        $rowId = [int]$row.ProcessId
        if ($byId.ContainsKey($rowId)) {
            throw "ram-sample: pid $rowId appears twice in one Win32_Process snapshot (reused pid)"
        }
        $byId[$rowId] = $row
        $parentId = [int]$row.ParentProcessId
        if (-not $childrenOf.ContainsKey($parentId)) {
            $childrenOf[$parentId] = [System.Collections.Generic.List[object]]::new()
        }
        $childrenOf[$parentId].Add($row)
    }
    if (-not $byId.ContainsKey($RootId)) { throw "ram-sample: root pid $RootId is not a live process" }

    $closure = [System.Collections.Generic.List[object]]::new()
    $pending = [System.Collections.Generic.List[int]]::new()
    $pending.Add($RootId)
    $expanded = @{}
    while ($pending.Count -gt 0) {
        $currentId = $pending[$pending.Count - 1]
        $pending.RemoveAt($pending.Count - 1)
        # Reachable twice means a parent link closed on itself or a pid was
        # reused between the parent rows of one snapshot: not a real tree.
        if ($expanded.ContainsKey($currentId)) {
            throw "ram-sample: pid $currentId is reachable twice from root pid $RootId (reused pid)"
        }
        $expanded[$currentId] = $true
        if (-not $byId.ContainsKey($currentId)) {
            throw "ram-sample: pid $currentId left the process table during sampling"
        }
        $closure.Add($byId[$currentId])
        if ($closure.Count -gt $script:RamSampleMemberLimit) {
            throw "ram-sample: tree from root pid $RootId exceeds $($script:RamSampleMemberLimit) members"
        }
        $kids = $childrenOf[$currentId]
        if ($null -eq $kids) { continue }
        $parentCreated = $byId[$currentId].CreationDate
        if ($null -eq $parentCreated) { throw "ram-sample: pid $currentId has no creation time" }
        foreach ($kid in $kids) {
            $kidCreated = $kid.CreationDate
            if ($null -eq $kidCreated) { throw "ram-sample: pid $($kid.ProcessId) has no creation time" }
            # A parent link only names a pid. A child created before that pid's
            # current process holds the link from an earlier, exited process
            # (stale parent pid) and is not a descendant of this one.
            if ([datetime]$kidCreated -lt [datetime]$parentCreated) { continue }
            $pending.Add([int]$kid.ProcessId)
        }
    }
    return $closure.ToArray()
}

# Membership with a creation-time identity per pid. The identity is what makes
# a pid safe to compare across samples; a pid alone can be handed to a new
# process once the old one exits.
function Get-RamTreeMembers {
    param([Parameter(Mandatory)][int]$RootId)

    $members = [System.Collections.Generic.List[object]]::new()
    foreach ($row in (Get-RamTreeClosure -RootId $RootId)) {
        $created = $row.CreationDate
        if ($null -eq $created) { throw "ram-sample: pid $($row.ProcessId) has no creation time" }
        $isRenderer = ($null -ne $row.CommandLine) -and
            ($row.CommandLine -match '(?:^|\s)"?--type=renderer(?:["\s]|$)')
        $members.Add([pscustomobject]@{
            Id = [int]$row.ProcessId
            Created = [datetime]$created
            Renderer = [bool]$isRenderer
        })
    }
    return $members.ToArray()
}

# Sum private working set and private commit across the live tree of one
# launch. The tree is read before the performance counters and again after:
# members that joined, left or changed start time between the two reads make
# the byte totals meaningless, so they are named failures, not noise.
function Measure-RamTree {
    [CmdletBinding()]
    param([Parameter(Mandatory)][int]$RootId)

    $before = @(Get-RamTreeMembers -RootId $RootId)
    $perfRows = @(Get-CimInstance -ClassName Win32_PerfRawData_PerfProc_Process -OperationTimeoutSec $script:RamSampleQuerySeconds)
    $after = @(Get-RamTreeMembers -RootId $RootId)

    if ($before.Count -ne $after.Count) {
        throw "ram-sample: tree membership changed during sampling ($($before.Count) to $($after.Count) members)"
    }
    $laterById = @{}
    foreach ($member in $after) { $laterById[$member.Id] = $member }
    foreach ($member in $before) {
        if (-not $laterById.ContainsKey($member.Id)) {
            throw "ram-sample: pid $($member.Id) left the tree during sampling (orphan)"
        }
        if ($laterById[$member.Id].Created.Ticks -ne $member.Created.Ticks) {
            throw "ram-sample: pid $($member.Id) start time changed during sampling (reused pid)"
        }
    }

    if ($perfRows.Count -eq 0) {
        throw 'ram-sample: Win32_PerfRawData_PerfProc_Process returned no rows'
    }
    # _Total and Idle carry no process identity (IDProcess 0); two instances
    # claiming one pid cannot be told apart, so that pid is refused below.
    $perfById = @{}
    $ambiguousIds = @{}
    foreach ($row in $perfRows) {
        $perfId = [int]$row.IDProcess
        if ($perfId -le 0) { continue }
        if ($perfById.ContainsKey($perfId)) {
            $ambiguousIds[$perfId] = $true
            continue
        }
        $perfById[$perfId] = $row
    }

    [int64]$working = 0
    [int64]$commit = 0
    [int]$renderers = 0
    $members = [System.Collections.Generic.List[object]]::new()
    foreach ($member in $before) {
        if ($ambiguousIds.ContainsKey($member.Id)) {
            throw "ram-sample: more than one perf instance claims pid $($member.Id) (duplicate join)"
        }
        if (-not $perfById.ContainsKey($member.Id)) {
            throw "ram-sample: no perf instance for pid $($member.Id) (missing join)"
        }
        $counters = $perfById[$member.Id]
        if ($null -eq $counters.WorkingSetPrivate -or $null -eq $counters.PrivateBytes) {
            throw "ram-sample: pid $($member.Id) has unavailable counters"
        }
        [int64]$workingSetBytes = [int64]$counters.WorkingSetPrivate
        [int64]$privateBytes = [int64]$counters.PrivateBytes
        if ($workingSetBytes -lt 0 -or $privateBytes -le 0) {
            throw "ram-sample: pid $($member.Id) reports unusable counters"
        }
        $working += $workingSetBytes
        $commit += $privateBytes
        if ($member.Renderer) { $renderers++ }
        $members.Add([pscustomobject]@{ Id = $member.Id; Created = $member.Created })
    }
    if ($renderers -eq 0) { throw "ram-sample: no renderer under root pid $RootId" }

    [pscustomobject]@{
        Working = [int64]$working
        Commit = [int64]$commit
        Renderers = [int]$renderers
        Members = $members.ToArray()
    }
}

# The extracted image must be idle both before launch and after shutdown.
# Check the whole snapshot before filtering by PID: an unsampled intermediate
# parent may already be gone, leaving no edge back to a sampled process.
function Get-RamPackageCensus([string]$ExePath, [int]$TimeoutSeconds, [string]$Stage) {
    try {
        $rows = @(Get-CimInstance -ClassName Win32_Process -Property Name,ExecutablePath,ProcessId,ParentProcessId,CreationDate `
            -OperationTimeoutSec $TimeoutSeconds -ErrorAction Stop)
    } catch { throw "ram-arm: stage=$Stage cause=census_failed" }
    if ($rows.Count -eq 0) { throw "ram-arm: stage=$Stage cause=empty_census" }
    $name = [IO.Path]::GetFileName($ExePath)
    foreach ($row in $rows) {
        $image = [string]$row.ExecutablePath
        if ($image.StartsWith('\\?\')) { $image = $image.Substring(4) }
        if ([string]::IsNullOrWhiteSpace($image) -or -not [IO.Path]::IsPathFullyQualified($image)) {
            if ($row.Name -ieq $name) { throw "ram-arm: stage=$Stage cause=ambiguous_image" }
            continue
        }
        try { $image = [IO.Path]::GetFullPath($image) }
        catch { throw "ram-arm: stage=$Stage cause=ambiguous_image" }
        if ([string]::Equals($image, $ExePath, [StringComparison]::OrdinalIgnoreCase)) {
            throw "ram-arm: stage=$Stage cause=package_running"
        }
    }
    return $rows
}

# Also reject surviving sampled identities and direct children of any
# sampled parent, even when its own row has disappeared. No PID kills.
function Get-RamLateDescendants {
    param(
        [Parameter(Mandatory)][int]$RootId,
        [Parameter(Mandatory)][datetime]$Exited,
        [Parameter(Mandatory)][string]$ExePath,
        [Parameter(Mandatory)]$Members,
        [Parameter(Mandatory)][int]$TimeoutSeconds
    )
    $parents = @{}
    foreach ($member in $Members) {
        $id = [int]$member.Id
        if ($id -le 0 -or $parents.ContainsKey($id) -or $null -eq $member.Created) {
            throw 'ram-arm: stage=descendants cause=ambiguous_sample'
        }
        $parents[$id] = [datetime]$member.Created
    }
    if (-not $parents.ContainsKey($RootId) -or $parents[$RootId] -gt $Exited) {
        throw 'ram-arm: stage=descendants cause=root_identity'
    }
    $rows = @(Get-RamPackageCensus -ExePath $ExePath -TimeoutSeconds $TimeoutSeconds -Stage descendants)
    $seen = @{}
    foreach ($row in $rows) {
        $id = [int]$row.ProcessId
        $parent = [int]$row.ParentProcessId
        if ($null -eq $row.ProcessId -or $null -eq $row.ParentProcessId -or $seen.ContainsKey($id)) {
            throw 'ram-arm: stage=descendants cause=ambiguous_census'
        }
        $seen[$id] = $true
        if (-not ($parents.ContainsKey($id) -or $parents.ContainsKey($parent))) { continue }
        if ($null -eq $row.CreationDate) { throw 'ram-arm: stage=descendants cause=unknown_start' }
        $created = [datetime]$row.CreationDate
        if ($parents.ContainsKey($id)) {
            if ($created.Ticks -ne $parents[$id].Ticks) { throw 'ram-arm: stage=descendants cause=reused_pid' }
        } else {
            # A stale link predating this parent is not its child. Never
            # assume a later link is safe just because the parent has gone.
            if ($created -lt $parents[$parent]) { continue }
            if ($parent -eq $RootId -and $created -gt $Exited) {
                throw 'ram-arm: stage=descendants cause=ambiguous_parent'
            }
        }
        [pscustomobject]@{ Id = $id; Created = $created }
    }
}
