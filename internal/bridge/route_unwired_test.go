package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type unwiredJobsReader struct{}

func (unwiredJobsReader) Start(context.Context, seam.JobStartIntent, seam.JobProcessSpec) (seam.JobAdmission, error) {
	return seam.JobAdmission{}, nil
}
func (unwiredJobsReader) List(context.Context, seam.JobControlActor, seam.JobListQuery) (seam.JobList, error) {
	return seam.JobList{}, nil
}
func (unwiredJobsReader) Status(context.Context, seam.JobControlActor, seam.JobTarget) (seam.JobStatus, error) {
	return seam.JobStatus{}, nil
}
func (unwiredJobsReader) Output(context.Context, seam.JobControlActor, seam.JobOutputQuery) (seam.JobOutputPage, error) {
	return seam.JobOutputPage{}, nil
}
func (unwiredJobsReader) Cancel(context.Context, seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	return seam.JobCancelAdmission{}, nil
}

type unwiredArchiveReader struct{ *startupConversationsStub }

func (unwiredArchiveReader) ArchiveConversation(context.Context, seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	return seam.ConversationArchiveReply{}, nil
}
func (unwiredArchiveReader) UnarchiveConversation(context.Context, seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	return seam.ConversationArchiveReply{}, nil
}
func (unwiredArchiveReader) DeleteConversation(context.Context, seam.ConversationArchiveCommand) (seam.ConversationArchiveReply, error) {
	return seam.ConversationArchiveReply{}, nil
}
func (unwiredArchiveReader) ListArchivedConversations(context.Context) (seam.ArchivedConversationList, error) {
	return seam.ArchivedConversationList{}, nil
}

func TestUnwiredReadRoutesKeepCauseInLogOnly(t *testing.T) {
	endpoint := &seam.SurfaceEndpoint{EndpointID: "endpoint-1", PrincipalID: "principal-1", HostID: "host-1"}
	rows := []struct {
		name, schema, payload, cause string
		deps                         func(*slog.Logger) Deps
	}{
		{"continuity route owner", SchemaAgentRoute, `{}`, "Conversation continuity is unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"conversation route owner", SchemaConversationCatalog, `{}`, "Conversation workflow is unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"jobs route owner", SchemaJobsList, `{}`, "Command jobs are unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"goal efficiency route owner", SchemaGoalEfficiencyHistory, `{}`, "Goal efficiency comparisons are unavailable on this host.", func(*slog.Logger) Deps { return Deps{} }},
		{"elapsed-time policy reader", SchemaTimePolicySummary, `{}`, "Elapsed-time policy measurement is unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"estimated-money policy reader", SchemaMoneyPolicySummary, `{}`, "Estimated-money policy measurement is unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"host diagnostics reader", SchemaHostDiagnostics, `{}`, "host diagnostics are unavailable", func(*slog.Logger) Deps { return Deps{} }},
		{"request targets reader", seam.SchemaRequestTargetsRead, `{}`, "Request targets are unavailable.", func(*slog.Logger) Deps { return Deps{} }},
		{"usage history reader", seam.SchemaUsageHistory, `{"days":30}`, "Usage history is unavailable on this host.", func(*slog.Logger) Deps { return Deps{} }},
		{"usage summary reader", SchemaUsageSummary, `{}`, "usage authority is unavailable", func(*slog.Logger) Deps { return Deps{} }},
		{"window state owner", SchemaConversationWindowState, `{}`, "Saved chat tabs are unavailable.", func(log *slog.Logger) Deps {
			return Deps{Conversations: &startupConversationsStub{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"selection owner", SchemaConversationSelection, `{}`, "Saved conversation selection is unavailable.", func(log *slog.Logger) Deps {
			return Deps{Conversations: &startupConversationsStub{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"agent route owner", SchemaAgentRoute, `{}`, "Standing-agent destinations are unavailable.", func(log *slog.Logger) Deps {
			return Deps{Conversations: &startupConversationsStub{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"archive owner", SchemaConversationArchived, `{}`, "Archiving conversations is unavailable in this host.", func(log *slog.Logger) Deps {
			return Deps{Conversations: &startupConversationsStub{}, Journal: &startupJournalStub{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"archive pager owner", SchemaConversationArchived, `{"cursor":"next"}`, "Archive pagination is unavailable in this host.", func(log *slog.Logger) Deps {
			return Deps{Conversations: unwiredArchiveReader{&startupConversationsStub{}}, Journal: &startupJournalStub{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"held-result reader", SchemaJobsHeldResults, `{}`, "Held job result review is unavailable.", func(log *slog.Logger) Deps {
			return Deps{Jobs: unwiredJobsReader{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
		{"job action reader", seam.SchemaJobsActions, `{}`, "Command action history is unavailable.", func(log *slog.Logger) Deps {
			return Deps{Jobs: unwiredJobsReader{}, Endpoint: endpoint, Lanes: NewLanes(log)}
		}},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// The lane worker that posts the reply logs job.settled after it,
			// so the sink is shared with that goroutine.
			var output syncBuffer
			log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
			deps := row.deps(log)
			deps.Log = log
			page := &fakePageChannel{}
			Attach(page, deps)
			page.invoke("query", rawEnvelope(t, row.schema, "unwired-read", json.RawMessage(row.payload)))
			waitForPosts(t, page, 1)
			if deps.Lanes != nil {
				// Read the log only once the lane job has settled.
				if err := deps.Lanes.Close(context.Background()); err != nil {
					t.Fatal(err)
				}
			}

			posts := page.snapshot()
			if len(posts) != 1 {
				t.Fatalf("route posted %d replies, want 1", len(posts))
			}
			err, ok := posts[0].payload.(errorPayload)
			if !ok {
				t.Fatalf("route reply has type %T, want errorPayload", posts[0].payload)
			}
			if err.Error.Code != seam.CodeRouteUnavailable {
				t.Errorf("code = %q, want %q", err.Error.Code, seam.CodeRouteUnavailable)
			}
			if err.Payload.Message != "Could not complete this request." || err.Payload.CauseType != seam.RefusalUnclassified {
				t.Errorf("caller saw cause %q / %q", err.Payload.Message, err.Payload.CauseType)
			}
			wire, marshalErr := json.Marshal(err.Payload)
			if marshalErr != nil || strings.Contains(string(wire), row.cause) {
				t.Errorf("internal cause reached caller payload %s (marshal error %v)", wire, marshalErr)
			}
			logs := output.String()
			if !strings.Contains(logs, row.cause) || !strings.Contains(logs, "receipt=true") || strings.Count(logs, "level=WARN") != 1 {
				t.Errorf("want one warning log with receipt and cause %q, got %s", row.cause, logs)
			}
		})
	}
}
