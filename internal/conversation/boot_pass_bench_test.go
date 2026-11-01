package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// bootFixture writes n synthetic conversations of linesPer message lines each
// through the real TranscriptFiles writers: a root fact, a tenth with Discord
// and inbox facts, one in fifty with an unfinished admission.
func bootFixture(tb testing.TB, root string, n, linesPer int) {
	tb.Helper()
	ctx := context.Background()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		tb.Fatal(err)
	}
	body := json.RawMessage(`{"blocks":[{"type":"text","text":"` + strings.Repeat("lorem ipsum dolor ", 20) + `"}]}`)
	at := time.Now().UTC()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("bootpass-%05d", i)
		if err = files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: "agent", CreatedAt: at}); err != nil {
			tb.Fatal(err)
		}
		msgs := make([]Message, 0, linesPer)
		for g := int64(1); len(msgs) < linesPer; g++ {
			for _, role := range []string{"user", "assistant"} {
				msgs = append(msgs, Message{MessageID: fmt.Sprintf("%s-%d-%s", id, g, role), ConversationID: id, Generation: g, Role: role, CreatedAt: at, Content: body})
			}
		}
		if _, err = files.AppendCopiedMessages(ctx, id, msgs); err != nil {
			tb.Fatal(err)
		}
		if err = files.AppendFact(ctx, id, factHead, Head{ConversationID: id, HeadID: "head-" + id, Generation: int64(linesPer / 2), CommittedAt: at}); err != nil {
			tb.Fatal(err)
		}
		if err = files.AppendFact(ctx, id, factMeta, ConversationMeta{Title: "t " + id, TitleSource: "operator", Revision: 1, RootID: id}); err != nil {
			tb.Fatal(err)
		}
		if i%10 == 0 {
			ev := discordEventLine{IntegrationID: "int", EventID: "ev-" + id, BotID: "bot", OperatorID: "op", DMChannelID: "dm", ItemID: seam.OpaqueID("item-" + id)}
			if err = files.AppendFact(ctx, id, factDiscordEventAdmitted, ev); err != nil {
				tb.Fatal(err)
			}
			item := seam.InboxItem{ItemID: seam.OpaqueID("q-" + id), ConversationID: seam.OpaqueID(id), Origin: "operator", Content: seam.TextContent("hi"), State: "pending", CreatedAt: at}
			if err = files.AppendFact(ctx, id, factInboxQueue, inboxQueueLine{Op: "queue", ItemID: item.ItemID, Item: &item}); err != nil {
				tb.Fatal(err)
			}
		}
		if i%50 == 0 {
			accepted, _ := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: seam.OpaqueID("op-" + id)}})
			if _, err = files.AppendAdmission(ctx, id, "op-"+id, 1, accepted, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
				tb.Fatal(err)
			}
		}
	}
}

// BenchmarkBootPasses times each restart pass over the transcript folder, cold
// (a fresh TranscriptFiles per iteration, as at process start), and reports
// per-pass milliseconds. Run:
//
//	go test ./internal/conversation -run '^$' -bench BootPasses -benchtime 1x
func BenchmarkBootPasses(b *testing.B) {
	slog.SetDefault(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	for _, n := range []int{50, 500, 2000} {
		b.Run(fmt.Sprintf("conversations=%d", n), func(b *testing.B) {
			root := b.TempDir()
			bootFixture(b, root, n, 300)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				files, err := NewTranscriptFiles(root)
				if err != nil {
					b.Fatal(err)
				}
				ctx := context.Background()
				store := &Store{log: slog.Default(), policyParksEnabled: true, currentEndpoint: &seam.SurfaceEndpoint{}, transcriptFiles: files}
				var total time.Duration
				pass := func(name string, run func() error) {
					start := time.Now()
					if err := run(); err != nil {
						b.Fatalf("%s: %v", name, err)
					}
					d := time.Since(start)
					total += d
					b.ReportMetric(float64(d.Microseconds())/1000, name+"_ms")
				}
				pass("discord", func() error { _, _, _, e := files.RebuildDiscordRoutes(); return e })
				pass("rollovers", func() error { return store.rebuildCommittedRollovers(ctx, files) })
				pass("holds", func() error { return store.rebuildPolicyHolds(ctx, files) })
				pass("admissions", func() error {
					_, _, e := files.SettleUnfinishedAdmissions(ctx, func(string) bool { return true })
					return e
				})
				pass("inbox", func() error { _, _, _, e := files.UnclaimedInboxItems(ctx); return e })
				pass("catalog", func() error {
					ids, e := files.ConversationIDs(ctx)
					for _, id := range ids {
						if e == nil {
							_, e = conversationFactsFrom(ctx, files, seam.OpaqueID(id))
						}
					}
					return e
				})
				b.ReportMetric(float64(total.Microseconds())/1000, "total_ms")
			}
		})
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
