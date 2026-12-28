package main

// The hosted RAM pilot's finished command jobs: 12,752 terminal successes
// under jobs/command, sized by rank from the observed command-job deciles.
// Each body is the command-job record the Jobs list decodes (internal/jobs),
// with a generated PowerShell audit script in the command, args and argv
// fields exactly as the exec runtime records a pwsh invocation. The script is
// data: nothing here runs it.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	commandJobCount     = 12752
	commandJobsTotal    = 109411038
	commandTitleRunes   = 200 // internal/jobs/title.go maxTitleRunes
	commandStandingRole = "agent:prime:main"
	commandExecutable   = `C:\Program Files\PowerShell\7\pwsh.exe`
)

// commandJobDeciles are eleven ascending file sizes at ranks 0%,10%,...100%.
var commandJobDeciles = [11]int{5636, 6708, 6946, 7115, 7248, 7365, 7484, 7632, 7844, 8716, 66168}

// commandJobBody is the body of a command job file (internal/jobs body).
type commandJobBody struct {
	Record seam.JobRecord `json:"record"`
}

func seedCommands(root string, now time.Time, machine string) {
	targets := sizes(commandJobCount, commandJobsTotal, commandJobDeciles)
	total := 0
	oldest, newest := "", ""
	for i := 1; i <= commandJobCount; i++ {
		jobID := id(100000 + i)
		// CreatedAt rises with i; the Jobs list sorts newest first by
		// CreatedAt and then JobID (internal/jobs/query.go), so the first
		// page is i=12752 down to i=12653.
		created := now.Add(-time.Duration(commandJobCount+1-i) * time.Second)
		updated := created.Add(2 * time.Second)
		if updated.After(now) {
			updated = now
		}
		baseJob, err := commandEnvelope(jobID, created, updated, commandRecord(i, jobID, created, updated, machine, ""))
		if err != nil {
			panic("ramseed: encode command " + jobID + ": " + err.Error())
		}
		base, err := json.Marshal(baseJob)
		if err != nil {
			panic("ramseed: encode command envelope " + jobID + ": " + err.Error())
		}
		// A full script replaces every title with its first 200 runes plus
		// an ellipsis; account for that growth before sizing the script.
		growth := commandTitleRunes + len("…") - len(baseJob.Title)
		if growth < 0 {
			growth = 0
		}
		budget := targets[i-1] - len(base) - growth
		if budget <= 0 {
			panic("ramseed: command target smaller than its envelope: " + jobID)
		}
		script := commandScript(i, jobID, created, budget)
		if len(script) <= commandTitleRunes {
			panic("ramseed: command script below the title bound: " + jobID)
		}
		envelope, err := commandEnvelope(jobID, created, updated, commandRecord(i, jobID, created, updated, machine, script))
		if err != nil {
			panic("ramseed: encode command " + jobID + ": " + err.Error())
		}
		rel := jobfiles.EnvelopePath("command", jobID, false)
		total += save(root, rel, envelope)
		// The newest-first listing walks files by modification time
		// (internal/jobfiles/fast_recent.go); the file's time must be its
		// record's CreatedAt or that walk reads the whole folder.
		name := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.Chtimes(name, created, created); err != nil {
			panic("ramseed: touch " + rel + ": " + err.Error())
		}
		if i == 1 {
			oldest = jobID
		}
		if i == commandJobCount {
			newest = jobID
		}
	}
	fmt.Printf("ramseed commands jobs=%d bytes=%d oldest=%s newest=%s\n", commandJobCount, total, oldest, newest)
}

// commandEnvelope is the jobfiles envelope internal/jobs writes for a terminal
// command record: kind command, derived state and owner, body last.
func commandEnvelope(jobID string, created, updated time.Time, record seam.JobRecord) (jobfiles.Job, error) {
	body, err := json.Marshal(commandJobBody{Record: record})
	if err != nil {
		return jobfiles.Job{}, err
	}
	return jobfiles.Job{
		ID:    jobID,
		Kind:  "command",
		Title: commandTitle(record.Command),
		State: jobfiles.StateDone,
		Owner: jobfiles.Owner{ConversationID: parent, StandingAgentID: commandStandingRole},
		// A finished job's cause is empty; reason_code carries the success.
		CreatedAt: created,
		UpdatedAt: updated,
		Body:      body,
	}, nil
}

// commandTitle mirrors internal/jobs/title.go: the command line plus its args,
// cut to the envelope's bound.
func commandTitle(c seam.JobCommand) string {
	name := c.Command
	if name == "" {
		name = c.Executable
	}
	title := strings.Join(append([]string{name}, c.Args...), " ")
	if runes := []rune(title); len(runes) > commandTitleRunes {
		title = string(runes[:commandTitleRunes]) + "…"
	}
	return title
}

func commandRecord(i int, jobID string, created, updated time.Time, machine, script string) seam.JobRecord {
	argv := []string{"-NoProfile", "-NonInteractive", "-Command", script}
	owner := seam.HostProcessIdentity{
		MachineID:     machine,
		PID:           uint32(9000 + i%50000),
		CreationToken: fmt.Sprintf("%d", 134000000000000000+int64(i)*7919),
	}
	process := seam.HostProcessIdentity{
		MachineID:     machine,
		PID:           uint32(14000 + i%60000),
		CreationToken: fmt.Sprintf("%d", 134000000050000000+int64(i)*104729),
	}
	exitCode := int64(0)
	return seam.JobRecord{
		JobTarget: seam.JobTarget{JobID: seam.OpaqueID(jobID), JobAttemptID: seam.OpaqueID(id(300000 + i))},
		JobStartIntent: seam.JobStartIntent{
			Producer: commandProducer(i),
			Command: seam.JobCommand{
				Command:         script,
				Args:            append([]string(nil), argv...),
				Runtime:         "pwsh",
				Workdir:         "C:/Example/pilot/project/alpha",
				ResolvedWorkdir: "C:/Example/pilot/project/alpha",
				ResolvedRuntime: "pwsh",
				Executable:      commandExecutable,
				Argv:            argv,
			},
			Owner: owner,
		},
		ReceiptID:       seam.OpaqueID(id(400000 + i)),
		State:           seam.JobTerminal,
		Outcome:         seam.JobSucceeded,
		ControlRevision: 3,
		Process:         &process,
		Exit: &seam.JobProcessExit{
			RootExited: true, RootExitCode: &exitCode, GroupEmpty: true,
			OutputDrainComplete: true, ObservedAt: updated,
		},
		ReasonCode: "root_zero_group_empty",
		CreatedAt:  created,
		UpdatedAt:  updated,
	}
}

func commandProducer(i int) seam.JobProducer {
	return seam.JobProducer{
		PrincipalID:     principal,
		HostID:          seam.OpaqueID(id(910000)),
		Kind:            "message.dispatch",
		ConversationID:  parent,
		StandingAgentID: commandStandingRole,
		OperationID:     seam.OpaqueID(id(500000 + i)),
		UsageAttemptID:  seam.OpaqueID(id(800000 + i)),
		ToolCallID:      seam.OpaqueID(id(600000 + i)),
		ConfigRevision:  seam.ConfigRevisionInt(4127),
	}
}

// commandScript builds a plausible inert PowerShell audit of the workspace.
// The script occupies Command, Args[3] and Argv[3], so its serialized cost is
// three times its bytes plus one byte per newline per copy. Lines are complete
// statements, so stopping between them leaves a valid script. budget is in
// serialized bytes, excluding the footer it reserves.
func commandScript(i int, jobID string, created time.Time, budget int) string {
	var b bytes.Buffer
	lines := 0
	put := func(s string) {
		b.WriteString(s)
		b.WriteByte('\n')
		lines++
	}
	used := func() int { return 3 * (b.Len() + lines) }
	for _, s := range []string{
		"# gormlin workspace audit " + jobID,
		"# prepared " + created.UTC().Format(time.RFC3339) + " for the hosted RAM pilot",
		"$ErrorActionPreference = 'Stop'",
		"Set-StrictMode -Version Latest",
		"$root = 'C:/Example/pilot/project/alpha'",
		"$report = New-Object System.Collections.Generic.List[object]",
		"$checks = New-Object System.Collections.Generic.List[string]",
	} {
		put(s)
	}
	footer := []string{
		"$report | Sort-Object area | Format-Table -AutoSize | Out-String -Width 220 | Write-Output",
		"Write-Output ('audit complete ' + $report.Count + ' areas ' + $checks.Count + ' checks')",
	}
	footerBytes := 0
	for _, s := range footer {
		footerBytes += len(s) + 1
	}
	budget -= 3 * footerBytes
	for block := 0; ; block++ {
		stop := false
		for _, line := range commandBlock(i, block) {
			before, beforeLines := b.Len(), lines
			put(line)
			if used() > budget {
				added := 3 * ((b.Len() - before) + (lines - beforeLines))
				if used()-budget > added/2 {
					b.Truncate(before)
					lines = beforeLines
				}
				stop = true
				break
			}
		}
		if stop {
			break
		}
	}
	for _, s := range footer {
		put(s)
	}
	return b.String()
}

var (
	commandAreas = []string{
		"agent", "alerts", "bridge", "browser", "commandcenter", "config", "conversation",
		"dag", "diag", "filestore", "goals", "homes", "hostprocess", "jobcontrol",
		"jobfiles", "joboutput", "jobs", "jobprocess", "message", "palace", "provider",
		"runartifacts", "sandbox", "seam", "storage", "tools", "usage", "workexecution",
	}
	commandSubdirs = []string{"", "read", "write", "state", "store", "wire", "plan", "host", "ui", "test"}
)

// commandBlock is five complete statements for one unrolled audit check. The
// numbers, paths and revision differ per block and per job.
func commandBlock(i, block int) []string {
	h := commandHash(i, block)
	area := commandAreas[int(h%uint64(len(commandAreas)))]
	dir := "internal/" + area
	if sub := commandSubdirs[int(h>>8)%len(commandSubdirs)]; sub != "" {
		dir += "/" + sub
	}
	size := 3072 + int((h>>24)%1200000)
	revision := 40 + int((h>>40)%900)
	limit := size + 1024*(1+int((h>>48)%24))
	return []string{
		fmt.Sprintf("$files%d = Get-ChildItem -LiteralPath 'C:/Example/pilot/project/alpha/%s' -Filter '*.go' -Recurse -File", block, dir),
		fmt.Sprintf("$bytes%d = [int64](($files%d | Measure-Object -Property Length -Sum).Sum)", block, block),
		fmt.Sprintf("$report.Add([pscustomobject]@{ area = '%s'; files = $files%d.Count; bytes = $bytes%d; revision = %d })", dir, block, block, revision),
		fmt.Sprintf("if ($bytes%d -gt %d) { Write-Output ('%s is over the %d byte budget') }", block, limit, dir, limit),
		fmt.Sprintf("$checks.Add('%s revision %d files ' + $files%d.Count + ' bytes ' + $bytes%d)", dir, revision, block, block),
	}
}

func commandHash(i, block int) uint64 {
	x := uint64(i)*0x9E3779B97F4A7C15 + uint64(block+1)*0xBF58476D1CE4E5B9
	x ^= x >> 30
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 27
	x *= 0x94D049BB133111EB
	x ^= x >> 31
	return x
}
