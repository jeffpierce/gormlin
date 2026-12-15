package palace

// whiff_fixture_test.go — the production-shaped whiff fixture the budget,
// long-message, revision and warning tests share: a real Store, the Store's
// own embedding path against a fake Ollama on loopback, the wired authority
// projection, memories whose vectors are in the fake's cohort, and a log
// handler that keeps every record so a test can count what one whiff wrote.

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const whiffFixtureDims = 64

var whiffFixtureDigest = strings.Repeat("b", 64)

// whiffFixtureVector is a bag of words hashed into a small space: texts that
// share words point the same way, so the dense arm behaves like a real one.
func whiffFixtureVector(text string) []float32 {
	vector := make([]float32, whiffFixtureDims)
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}) {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(word))
		vector[hash.Sum32()%whiffFixtureDims]++
	}
	var norm float64
	for _, value := range vector {
		norm += float64(value * value)
	}
	if norm == 0 {
		vector[0] = 1
		return vector
	}
	for i := range vector {
		vector[i] /= float32(math.Sqrt(norm))
	}
	return vector
}

func whiffFixtureOllama() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"fixture:latest","digest":"sha256:%s"}]}`, whiffFixtureDigest)
		case "/api/show":
			fmt.Fprint(w, `{"model_info":{"fixture.context_length":8192}}`)
		case "/api/embed":
			var request struct {
				Input json.RawMessage `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			var inputs []string
			if err := json.Unmarshal(request.Input, &inputs); err != nil {
				var one string
				_ = json.Unmarshal(request.Input, &one)
				inputs = []string{one}
			}
			vectors := make([][]float32, len(inputs))
			for i, input := range inputs {
				vectors[i] = whiffFixtureVector(input)
			}
			_ = json.NewEncoder(w).Encode(embeddingReply{Model: "fixture:latest", Embeddings: vectors})
		default:
			http.NotFound(w, r)
		}
	})
}

type whiffFixtureMemory struct{ subject, content string }

type whiffFixture struct {
	store  *Store
	recall *RecallService
	log    *slog.Logger
	logs   *whiffLogRecords
}

// newWhiffFixture opens database "main" holding memories, each embedded in the
// fake's cohort, plus filler memories that share none of their words.
func newWhiffFixture(t *testing.T, memories []whiffFixtureMemory, filler int) *whiffFixture {
	t.Helper()
	return newWhiffFixtureOllama(t, memories, filler, whiffFixtureOllama())
}

// newWhiffFixtureOllama is newWhiffFixture over a caller-supplied Ollama stand-in,
// so a test can make the embedder as slow as the failure it protects.
func newWhiffFixtureOllama(t *testing.T, memories []whiffFixtureMemory, filler int, ollama http.Handler) *whiffFixture {
	t.Helper()
	logs := &whiffLogRecords{}
	log := slog.New(logs)
	store, err := Open(context.Background(), t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	server := httptest.NewServer(ollama)
	t.Cleanup(server.Close)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "5m", TimeoutSeconds: 30})
	for i := 0; i < filler; i++ {
		memories = append(memories, whiffFixtureMemory{subject: fmt.Sprintf("kitchen inventory %d", i),
			content: fmt.Sprintf("flour sugar salt shelf %d pantry jars", i)})
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	if err == nil {
		at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
		for i, row := range memories {
			id := int64(i + 1)
			engine.Memories[id] = &Memory{ID: id, CreatedAt: at, UpdatedAt: at, MemoryType: "note",
				Subject: row.subject, Content: row.content, Vector: whiffFixtureVector(row.subject + "\n" + row.content),
				EmbedModel: "fixture:latest", EmbedModelVersion: embeddingInputScheme, EmbedModelDigest: whiffFixtureDigest}
		}
		engine.NextID = int64(len(memories) + 1)
		err = store.saveSnapshotLocked("main")
	}
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	authority := NewAuthorityProjection(store, log)
	recall := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	return &whiffFixture{store: store, recall: recall, log: log, logs: logs}
}

func (f *whiffFixture) pipeline(source ProjectionSource, recall seam.PalaceRecallService) *WhiffPipeline {
	return NewWhiffPipeline(WhiffPipelineConfig{Recall: recall, Source: source,
		Embedder: NewStoreWhiffEmbedder(f.store), Databases: []string{"main"}, Log: f.log})
}

// write saves one memory as an agent would.
func (f *whiffFixture) write(t *testing.T, id int64, subject, content, expected string) seam.PalaceMemoryReceipt {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindWork, OperationID: "whiff-fixture-writer"})
	receipt, err := f.store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("whiff-fixture-%s-%d", subject, id),
		Database: "main", Action: "save", Memory: seam.PalaceMemory{ID: id, MemoryType: "note", Subject: subject, Content: content}})
	if err != nil {
		t.Errorf("fixture write: %v", err)
	}
	return receipt
}

type whiffLogRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
	text  string // the attributes in the order they were written
}

// whiffLogRecords keeps every record at every level.
type whiffLogRecords struct {
	mu      sync.Mutex
	records []whiffLogRecord
}

func (l *whiffLogRecords) Enabled(context.Context, slog.Level) bool { return true }
func (l *whiffLogRecords) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *whiffLogRecords) WithGroup(string) slog.Handler            { return l }
func (l *whiffLogRecords) Handle(_ context.Context, r slog.Record) error {
	record := whiffLogRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	parts := make([]string, 0, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		parts = record.add("", a, parts)
		return true
	})
	record.text = strings.Join(parts, " ")
	l.mu.Lock()
	l.records = append(l.records, record)
	l.mu.Unlock()
	return nil
}

// add flattens one attribute into the record. A group's members (a unit
// event's fields, counts and stage_ms) are kept under "group.key" and, when no
// top-level key already has the name, under their bare key too.
func (r *whiffLogRecord) add(prefix string, a slog.Attr, parts []string) []string {
	if a.Value.Kind() == slog.KindGroup {
		for _, member := range a.Value.Group() {
			parts = r.add(prefix+a.Key+".", member, parts)
		}
		return parts
	}
	value := a.Value.String()
	r.attrs[prefix+a.Key] = value
	if _, taken := r.attrs[a.Key]; prefix != "" && !taken {
		r.attrs[a.Key] = value
	}
	return append(parts, prefix+a.Key+"="+value)
}

func (l *whiffLogRecords) reset() {
	l.mu.Lock()
	l.records = nil
	l.mu.Unlock()
}

// matching returns the records at level (or every level, when nil) whose
// message is msg (or every message, when empty).
func (l *whiffLogRecords) matching(level *slog.Level, msg string) []whiffLogRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []whiffLogRecord
	for _, record := range l.records {
		if (level == nil || record.level == *level) && (msg == "" || record.msg == msg) {
			out = append(out, record)
		}
	}
	return out
}

func (r whiffLogRecord) String() string {
	return fmt.Sprintf("%s %q %s", r.level, r.msg, r.text)
}
