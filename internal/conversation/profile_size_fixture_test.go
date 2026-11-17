package conversation

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A data root the size of a long-used profile: 1,000 job files of about 36 KB
// on average (200 of them child assignments spread over five parents) and 76
// transcripts of about 220 MB together. Everything is generated here and
// written straight to disk, so the store first meets it as it would after a
// restart.
const (
	profileChildJobs    = 200
	profileOtherJobs    = 800
	profileTranscripts  = 76
	profileChildConvs   = 20
	profileParentOwners = 5
)

func profileConversationID(i int) string { return fmt.Sprintf("pconv-%03d", i) }

func profileChildJobID(i int) string { return fmt.Sprintf("child-%04d", i) }

// profileTurns spreads about 5,000 turns unevenly over the transcripts.
func profileTurns(i int) int { return 1 + (i*7919)%131 }

// profileRootOnce writes the profile-sized data root under root the first time
// and reuses it afterwards; a marker file records that it is complete. It
// returns the transcript bytes in the root.
func profileRootOnce(t *testing.T, root string) int64 {
	t.Helper()
	marker := filepath.Join(root, "profile-size-fixture.v1")
	if _, err := os.Stat(marker); err == nil {
		entries, err := os.ReadDir(filepath.Join(root, "transcripts"))
		if err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		t.Logf("fixture reused from %s", root)
		return total
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	total := writeProfileRoot(t, root)
	if err := os.WriteFile(marker, []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}
	return total
}

// writeProfileRoot writes the jobs and transcripts under root and returns the
// transcript bytes written.
func writeProfileRoot(t *testing.T, root string) int64 {
	t.Helper()
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(root, jobfiles.Folder), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < profileChildJobs; i++ {
		writeProfileJob(t, root, profileChildJob(t, i, base))
	}
	output := strings.Repeat("compiled ok; 0 warnings; output line of a long command run\n", 700)
	for i := 0; i < profileOtherJobs; i++ {
		body, err := json.Marshal(map[string]any{"record": map[string]any{"command": fmt.Sprintf("go test ./pkg%d/...", i), "exit_code": 0, "output_tail": output}})
		if err != nil {
			t.Fatal(err)
		}
		at := base.Add(time.Duration(i) * time.Minute)
		writeProfileJob(t, root, jobfiles.Job{ID: fmt.Sprintf("cmd-%04d", i), Kind: "command", Title: "command", State: jobfiles.StateDone, CreatedAt: at, UpdatedAt: at, Body: body})
	}
	dir := filepath.Join(root, "transcripts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var total int64
	for i := 0; i < profileTranscripts; i++ {
		total += writeProfileTranscript(t, dir, i, profileTurns(i), base.Add(time.Duration(i)*time.Hour))
	}
	return total
}

func profileChildJob(t *testing.T, i int, base time.Time) jobfiles.Job {
	return childAssignmentJob(t, i, base, profileConversationID(profileTranscripts-profileChildConvs+i%profileChildConvs))
}

// childAssignmentJob is child i's assignment: one of five parents asked for
// it, and its own conversation is child.
func childAssignmentJob(t *testing.T, i int, base time.Time, childConversation string) jobfiles.Job {
	t.Helper()
	owner := rosterOwner("p", fmt.Sprintf("r%d", i%profileParentOwners), profileConversationID(i%profileParentOwners))
	child := seam.OpaqueID(childConversation)
	created := base.Add(time.Duration(i) * time.Second)
	admission := seam.ChildAdmission{WorkOriginID: seam.OpaqueID(profileChildJobID(i)), OperationID: seam.OpaqueID(fmt.Sprintf("child-op-%d", i)), Producer: owner, ProducerRevision: 1,
		Source: seam.ConversationCoordinate{ConversationID: owner.ConversationID, StandingAgentID: owner.StandingAgentID},
		Child:  seam.ConversationCoordinate{ConversationID: child, StandingAgentID: "child-agent"}, CreatedAt: created}
	prompt := strings.Repeat("Read the package, change the function the brief names, build it and report what you saw. ", 80)
	command := canonicalChildCommand{ChildCreateCommand: seam.ChildCreateCommand{Title: fmt.Sprintf("worker %d", i),
		Input: seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: prompt}}}}}
	body, err := json.Marshal(childOriginRecord{Admission: admission, Command: command})
	if err != nil {
		t.Fatal(err)
	}
	return jobfiles.Job{ID: string(admission.WorkOriginID), Kind: childJobKind, Title: command.Title, State: jobfiles.StateDone,
		Owner: jobfiles.Owner{ConversationID: string(owner.ConversationID), StandingAgentID: "child-agent"}, CreatedAt: created, UpdatedAt: created, Body: body}
}

func writeProfileJob(t *testing.T, root string, job jobfiles.Job) {
	t.Helper()
	raw, err := json.Marshal(job)
	if err == nil {
		err = os.WriteFile(filepath.Join(root, jobfiles.Folder, job.ID+".json"), raw, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// writeProfileTranscript writes one conversation: its root, title and empty
// head, then turns committed as the store commits them (admission, user and
// assistant bodies, the result that publishes the pair).
func writeProfileTranscript(t *testing.T, dir string, i, turns int, start time.Time) int64 {
	t.Helper()
	conversation := profileConversationID(i)
	transcriptID, err := TranscriptID(conversation)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "gen-"+strings.TrimPrefix(transcriptID, "gen:")+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewWriterSize(file, 1<<20)
	var written int64
	put := func(line transcriptFileLine) {
		line.Version, line.ConversationID, line.TranscriptID = transcriptFileVersion, conversation, transcriptID
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		n, err := out.Write(append(raw, '\n'))
		if err != nil {
			t.Fatal(err)
		}
		written += int64(n)
	}
	agent := StandingAgentID
	if i >= profileTranscripts-profileChildConvs {
		agent = "child-agent"
	}
	fact := func(name string, value any, at time.Time) {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		put(transcriptFileLine{EntryID: newUUID(), Kind: factKinds, Fact: name, At: at, Value: raw})
	}
	fact(factRoot, ConversationRoot{StandingAgentID: agent, CreatedAt: start}, start)
	fact(factMeta, ConversationMeta{Title: "Conversation " + conversation, TitleSource: "preserved", Revision: 1, RootID: conversation}, start)
	fact(factHead, Head{ConversationID: conversation, HeadID: "head-0-" + conversation, Generation: 0, CommittedAt: start}, start)
	answer := strings.Repeat("The change builds; the page shows the new row and the log names the read. ", 240)
	question := strings.Repeat("Please look at the roster read and say what it costs. ", 25)
	for g := int64(1); g <= int64(turns); g++ {
		at := start.Add(time.Duration(g) * time.Minute)
		op := fmt.Sprintf("op-%s-%d", conversation, g)
		accepted, _ := json.Marshal(map[string]any{"operation_id": op, "input": map[string]any{"blocks": []any{map[string]string{"type": "text", "text": question}}}})
		put(transcriptFileLine{EntryID: newUUID(), Kind: "admission", OperationID: op, ConversationGeneration: g - 1, At: at, Accepted: accepted})
		userID := fmt.Sprintf("msg-u-%s-%d", conversation, g)
		for _, body := range []struct{ role, id, text string }{{"user", userID, question}, {"assistant", fmt.Sprintf("msg-a-%s-%d", conversation, g), answer}} {
			content, _ := json.Marshal(seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: body.text}}})
			put(transcriptFileLine{EntryID: operationMessageEntryID(conversation, op, g, body.role), Kind: "message", OperationID: op, Role: body.role,
				ConversationGeneration: g, At: at, Message: &TranscriptFileMessage{MessageID: body.id, ConversationID: conversation, Generation: g,
					Role: body.role, OperationID: op, CreatedAt: at, Content: content}})
		}
		// A committed result line carries the whole result, the response included.
		result, _ := json.Marshal(map[string]any{"conversation_id": conversation, "operation_id": op, "conversation_head_id": fmt.Sprintf("head-%d-%s", g, conversation),
			"conversation_generation": g, "message_id": userID, "outcome": "completed", "usage": map[string]any{"input_tokens": 41234, "output_tokens": 2311},
			"response": seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: answer}}}, "working_turns": strings.Repeat("tool call and its observed result; ", 160)})
		put(transcriptFileLine{EntryID: resultEntryID(conversation, op, g), Kind: "result", OperationID: op, ConversationGeneration: g, At: at.Add(30 * time.Second), Result: result})
	}
	if err = out.Flush(); err == nil {
		err = file.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return written
}
