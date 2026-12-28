package main

// W2: the seeded child assignments: one job file per child of the invented
// parent under jobs/child, and the 3517 older ones the storage sweep moved
// into jobs/archive/child/<YYYY-MM>. Each record has the shape of
// conversation.childOriginRecord (child_state.go): admission, the command that
// asked for the child, its one retained result and the settlement that stops a
// start from rewriting it. The producer is the message.dispatch identity, so
// with no conversations on disk every child reads as a finished assignment.
import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	seedHotChildren      = 1578
	seedArchivedChildren = 3517
	seedChildKind        = "child"
	seedChildStep        = 97 * time.Second // one child per step, so no two share a roster cursor time
	seedChildSettleRoom  = 900              // steps left so no finished child's result lands in the future
	seedBriefBytes       = 1536             // the assignment brief most children keep
	seedBriefLargeBytes  = 4096             // ... and the smallest decile, where it is most of the file
	seedResponseFloor    = 1024
	seedResponseFrame    = 12 // the bytes `,"response":` adds to a record
	seedDeflateEvery     = 251
)

var (
	// Size deciles, ranks 0%,10%,...100% from the contract; sizes() scales them to the exact total.
	seedHotSizes      = [11]int{9080, 29906, 41901, 109165, 147365, 214483, 278317, 317268, 397176, 588036, 2138173}
	seedArchivedSizes = [11]int{12926, 29686, 32195, 34054, 35565, 37141, 38689, 40398, 42647, 46108, 825396}
	seedHotTotal      = 421193812
	seedArchivedTotal = 146882505
)

// seedChildRecord mirrors conversation.childOriginRecord (child_state.go).
type seedChildRecord struct {
	Admission       seam.ChildAdmission              `json:"admission"`
	Command         seedChildCommand                 `json:"command"`
	Results         []seam.ChildResultObservation    `json:"results,omitempty"`
	CaptureRefusals []seam.ChildResultCaptureRefusal `json:"capture_refusals,omitempty"`
	RestartSettled  *seedChildSettlement             `json:"restart_settled,omitempty"`
}

// seedChildCommand mirrors conversation.canonicalChildCommand: the accepted create command with its fields flattened.
type seedChildCommand struct {
	seam.ChildCreateCommand
}

// seedChildSettlement mirrors conversation.childRestartSettlement: the record that settles a child loaded at start (startSettledBy).
type seedChildSettlement struct {
	SettledAt time.Time `json:"settled_at"`
	Cause     string    `json:"cause"`
	JobState  string    `json:"job_state"`
}

// seedArchiveStamp mirrors jobfiles.archiveStamp (archive_stamp.go).
type seedArchiveStamp struct {
	ArchivedAt time.Time `json:"archived_at"`
}

// seedChildren writes every seeded child assignment and returns the bodyless headers of the hot ones, in the order the active set holds them.
func seedChildren(root string, now time.Time) []jobfiles.Job {
	hot := sizes(seedHotChildren, seedHotTotal, seedHotSizes)
	archived := sizes(seedArchivedChildren, seedArchivedTotal, seedArchivedSizes)
	headers := make([]jobfiles.Job, 0, seedHotChildren)
	hotBytes, archivedBytes := 0, 0
	ratio, sampled := 0.0, 0
	for i := 1; i <= seedHotChildren+seedArchivedChildren; i++ {
		var target int
		isArchived := i > seedHotChildren
		if isArchived {
			target = archived[i-1-seedHotChildren]
		} else {
			target = hot[i-1]
		}
		job, body := seedChild(i, seedChildCreated(i, now), target, isArchived)
		written := 0
		if isArchived {
			folder := "jobs/archive/child/" + job.UpdatedAt.Local().Format("2006-01")
			written = save(root, folder+"/"+job.ID+".json", job)
			save(root, folder+"/"+job.ID+jobfiles.ArchiveStampExt, seedArchiveStamp{ArchivedAt: job.UpdatedAt})
			archivedBytes += written
		} else {
			written = save(root, "jobs/child/"+job.ID+".json", job)
			// The active set holds bodyless headers, never a second copy of the body.
			job.Body = nil
			headers = append(headers, job)
			hotBytes += written
		}
		if i%seedDeflateEvery == 0 {
			ratio, sampled = ratio+seedDeflateRatio(body), sampled+1
		}
	}
	mean := 0.0
	if sampled > 0 {
		mean = ratio / float64(sampled)
	}
	fmt.Printf("ramseed children hot=%d hot_bytes=%d archived=%d archived_bytes=%d deflate1_sample=%d/%.3f\n",
		len(headers), hotBytes, seedArchivedChildren, archivedBytes, sampled, mean)
	return headers
}

// seedChild builds one child assignment of about target bytes and returns it
// with its marshalled body.
func seedChild(i int, created time.Time, target int, briefLarge bool) (jobfiles.Job, []byte) {
	origin := id(10000 + i)
	parentAt := seedCoordinate(parent, "agent:prime:main", 300000+i)
	child := seedCoordinate(id(400000+i), "agent:gormwright:main", 410000+i)
	producer := seedChildProducer()
	binding := seedChildBinding(i)
	title := seedChildTitles[(i*7)%len(seedChildTitles)]
	brief := seedBriefBytes
	if briefLarge {
		brief = seedBriefLargeBytes
	}
	adm := seam.ChildAdmission{
		SchemaVersion:      seam.ChildAdmissionSchema,
		WorkOriginID:       seam.OpaqueID(origin),
		CommandID:          oid(440000 + i),
		OperationID:        oid(420000 + i),
		TraceID:            oid(450000 + i),
		ReceiptID:          oid(430000 + i),
		Producer:           producer,
		ProducerRevision:   1,
		Source:             parentAt,
		Destination:        parentAt,
		Child:              child,
		RootConversationID: parent,
		Binding:            binding,
		ConfigRevision:     3,
		CatalogRevision:    7,
		CreatedAt:          created,
	}
	cmd := seedChildCommand{ChildCreateCommand: seam.ChildCreateCommand{CommandID: adm.CommandID, ProducerRevision: 1,
		Source: parentAt, Destination: parentAt, ChildStandingAgentID: "agent:gormwright:main", Binding: binding,
		ExpectedConfigRevision: 3, Title: title, Input: seedBrief(i, brief)}}
	observed := created.Add(time.Duration(2+i%13) * time.Minute)
	result := seam.ChildResultObservation{
		SchemaVersion:       seam.ChildResultSchema,
		ResultID:            oid(20000 + i),
		ReceiptID:           oid(460000 + i),
		ResultSequence:      1,
		ChildWorkOriginID:   seam.OpaqueID(origin),
		Producer:            producer,
		Child:               child,
		Parent:              parentAt,
		Source:              seam.ChildResultSource{Kind: "provider_result", OperationID: oid(490000 + i), ReceiptID: oid(491000 + i)},
		InvocationID:        oid(492000 + i),
		OriginalOperationID: oid(493000 + i),
		Outcome:             seam.OutcomeCompleted,
		SourceObservedAt:    observed,
		SourceDigest:        id(494000+i) + id(495000+i),
		CreatedAt:           observed,
	}
	rec := seedChildRecord{Admission: adm, Command: cmd, Results: []seam.ChildResultObservation{result},
		RestartSettled: &seedChildSettlement{SettledAt: observed.Add(time.Minute), Cause: "unfinished", JobState: jobfiles.StateDone}}
	if sequence := seedRefusalSequence(i); sequence > 0 {
		rec.CaptureRefusals = []seam.ChildResultCaptureRefusal{seedCaptureRefusal(i, sequence, origin, child, parentAt, observed)}
	}
	// The record without its response says what the response must supply. W3's
	// response lands within a few dozen bytes of the budget it is given.
	rec.Results[0].Response = response(i, max(target-len(seedMarshal(rec, origin+" base"))-seedResponseFrame, seedResponseFloor))
	body := seedMarshal(rec, origin)
	return jobfiles.Job{ID: origin, Kind: seedChildKind, Title: title, State: jobfiles.StateDone,
		Owner:     jobfiles.Owner{ConversationID: parent, StandingAgentID: "agent:gormwright:main"},
		CreatedAt: created, UpdatedAt: observed, Body: body}, body
}

// seedChildCreated places each child in id order: the hot ones were started last, the archived ones before them, each on its own step.
func seedChildCreated(i int, now time.Time) time.Time {
	age := seedChildSettleRoom + seedHotChildren - i
	if i > seedHotChildren {
		age = seedChildSettleRoom + seedHotChildren + seedArchivedChildren - (i - seedHotChildren)
	}
	return now.Add(-time.Duration(age) * seedChildStep)
}

// oid is id as the seam identity type.
func oid(n int) seam.OpaqueID { return seam.OpaqueID(id(n)) }

func seedCoordinate(conversation, agent string, head int) seam.ConversationCoordinate {
	return seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: seam.OpaqueID(agent), HeadID: oid(head), Generation: 1}
}

func seedChildProducer() seam.WorkProducerIdentity {
	return seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: parent, PrincipalID: principal,
		StandingAgentID: "agent:prime:main", ConversationID: parent}
}

func seedChildBinding(i int) seam.WorkBindingIntent {
	return seam.WorkBindingIntent{ModelBindingID: oid(480000 + i), AccountID: oid(481000 + i),
		RouteInstanceID: oid(482000 + i), RouteTypeID: oid(483000 + i), VendorModelID: "gpt-5.1-codex",
		ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: seam.CredentialReferenceID(id(484000 + i)),
		CredentialSourceID: oid(485000 + i), BillingLaneID: oid(486000 + i)}
}

// seedRefusalSequence names the two children whose source never qualified: sequence 1 on the first hot child, 2 on the first archived one.
func seedRefusalSequence(i int) int {
	switch i {
	case 1:
		return 1
	case seedHotChildren + 1:
		return 2
	}
	return 0
}

func seedCaptureRefusal(i, sequence int, origin string, child, parentAt seam.ConversationCoordinate, at time.Time) seam.ChildResultCaptureRefusal {
	return seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: oid(470000 + sequence),
		CommandID: oid(472000 + sequence), Sequence: int64(sequence), ChildWorkOriginID: seam.OpaqueID(origin), ParentConversationID: parent,
		Child: child, Parent: parentAt, Source: seam.ChildResultSource{Kind: "provider_result",
			OperationID: oid(490000 + i), ReceiptID: oid(491000 + i)}, Decision: "refused_terminal",
		Code: seam.CodeProtocolUnqualified, CauseType: "child_result_provider_receipt",
		Cause: "The retained provider result does not match its operation.", CreatedAt: at}
}

// seedBrief is the invented assignment brief a child started with: a
// task-shaped list, sized to the child's file rather than padded.
func seedBrief(i, target int) seam.Content {
	var b strings.Builder
	b.WriteString("Task " + id(10000+i) + ": " + seedChildTitles[(i*7)%len(seedChildTitles)] + ".\n\n")
	b.WriteString("Work in your own checkout. Report the commit, the lines you changed and the checks you ran; anything you did not observe is not a result.\n\n")
	for n := 1; b.Len() < target; n++ {
		fmt.Fprintf(&b, "%d. %s\n", n, seedBriefLine(i, n))
	}
	return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: b.String()}}}
}

func seedBriefLine(i, n int) string {
	file := seedBriefFiles[(i+n)%len(seedBriefFiles)]
	switch n % 5 {
	case 0:
		return fmt.Sprintf("Reproduce the failure through %s first; note the log line and the id it names (%s).", file, id(600000+i*16+n))
	case 1:
		return fmt.Sprintf("Change only the decision point in %s; leave the helpers around it alone.", file)
	case 2:
		return fmt.Sprintf("Run gofmt on %s, then go vet on its package, and report both.", file)
	case 3:
		return fmt.Sprintf("If the brief rests on a false premise, say so with the line in %s that proves it.", file)
	default:
		return fmt.Sprintf("Record what you observed for %s in the result; a claim you did not watch does not count.", file)
	}
}

func seedMarshal(v any, what string) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("ramseed: marshal " + what + ": " + err.Error())
	}
	return raw
}

// seedDeflateRatio compresses one body at best speed and reports its size ratio.
func seedDeflateRatio(raw []byte) float64 {
	if len(raw) == 0 {
		return 0
	}
	var buf bytes.Buffer
	writer, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		panic("ramseed: deflate writer: " + err.Error())
	}
	if _, err := writer.Write(raw); err != nil {
		panic("ramseed: deflate write: " + err.Error())
	}
	if err := writer.Close(); err != nil {
		panic("ramseed: deflate close: " + err.Error())
	}
	return float64(buf.Len()) / float64(len(raw))
}

var seedChildTitles = []string{
	"fix the dropped error at the write decision point",
	"keep the saved tab when a newer selection wins",
	"settle a child result once per start",
	"read an archived month folder without scanning the flat archive",
	"keep the usage line of a cancelled request",
	"log the cause before the retry is armed",
	"bound the roster page before it joins conversation metadata",
	"stop rewriting the active set on every start",
}

var seedBriefFiles = []string{
	"internal/conversation/child_state.go",
	"internal/conversation/child_result_read.go",
	"internal/jobfiles/active_set_file.go",
	"internal/conversation/worker_roster.go",
	"cmd/gormlin/boot.go",
	"frontend/src/bridge/client.ts",
	"internal/seam/child_result.go",
	"internal/conversation/child_restart_settled.go",
}
