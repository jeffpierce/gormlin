// Package artifactsvc is the host's Artifacts service: it composes the
// artifact record store (internal/tools/artifact) with the preview engines
// (internal/artifactpreview) and the operator-only open/reveal actions behind
// the gormlin.artifacts.*.v1 bridge routes.
package artifactsvc

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

const (
	defaultListLimit = 50
	maxListLimit     = 100
)

// Service implements seam.ArtifactService.
type Service struct {
	Store    *artifact.Store
	Objects  objects.Store
	OpenRoot string // <app data>/artifact-open
	Launcher Launcher
	Log      *slog.Logger

	eng            *engine
	warnedManifest sync.Map
	motwFails      atomic.Int32 // consecutive Zone.Identifier write failures
}

var _ seam.ArtifactService = (*Service)(nil)

// New builds the service. objectsRoot is the content-addressed store the
// artifact records point into; openRoot is where open_external writes files.
func New(store *artifact.Store, openRoot string, launcher Launcher, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if launcher == nil {
		launcher = execLauncher{}
	}
	return &Service{Store: store, Objects: store.Objects, OpenRoot: openRoot, Launcher: launcher, Log: log, eng: newEngine(log)}
}

func wire(r artifact.Receipt) seam.ArtifactReceipt {
	return seam.ArtifactReceipt{
		Schema: r.Schema, ID: r.ID, Version: r.Version, Title: r.Title, Family: seam.ArtifactFamily(r.Family),
		MediaType: r.MediaType, Filename: r.Filename, Language: r.Language, Digest: r.Digest, Size: r.Size,
		URI: r.URI, Conversation: r.Conversation, AuthorAgent: r.Author, OperationID: r.Operation, CreatedAt: r.CreatedAt,
	}
}

// List answers artifacts.list: latest versions, newest first, filtered and
// paged by an opaque keyset cursor so a page boundary never repeats or skips a
// row when new artifacts arrive.
func (s *Service) List(ctx context.Context, q seam.ArtifactsListQuery) seam.ArtifactsListReply {
	started := time.Now()
	limit := q.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	afterTime, afterID, hasCursor, err := decodeCursor(q.Cursor)
	if err != nil {
		return seam.ArtifactsListReply{Receipts: []seam.ArtifactReceipt{}, Failure: failureOf(CodeCursor, "The list position is no longer valid; reload the list.", err)}
	}
	all, skipped, cause := s.Store.All()
	if cause != nil && len(all) == 0 && skipped == 0 {
		// The same unreadable folder fails every list until someone fixes it: one
		// WARN per outage (gormlin:284), cleared when a list succeeds again.
		if _, seen := s.warnedManifest.LoadOrStore("list:"+cause.Error(), true); !seen {
			s.Log.Warn("artifact list failed", "module", "artifacts", "cause", cause,
				"action", "check that the artifact-records folder in the app data folder is readable")
		}
		return seam.ArtifactsListReply{Receipts: []seam.ArtifactReceipt{}, Failure: failureOf(CodeStore, "The artifact records could not be read.", cause)}
	}
	s.clearListWarning()
	if skipped > 0 {
		s.noteDamagedManifests(skipped, cause)
	}
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	matches := make([]artifact.Receipt, 0, len(all))
	for _, r := range all {
		if q.ConversationID != "" && r.Conversation != q.ConversationID {
			continue
		}
		if q.Family != "" && r.Family != string(q.Family) {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(r.Title), needle) && !strings.Contains(strings.ToLower(r.Filename), needle) {
			continue
		}
		matches = append(matches, r)
	}
	start := 0
	if hasCursor {
		// Receipts are newest first; resume at the first row strictly older
		// than the cursor row (equal timestamps break by id, descending).
		start = len(matches)
		for i, r := range matches {
			if olderThan(r.CreatedAt, r.ID, afterTime, afterID) {
				start = i
				break
			}
		}
	}
	end := min(start+limit, len(matches))
	page := make([]seam.ArtifactReceipt, 0, end-start)
	for _, r := range matches[start:end] {
		page = append(page, wire(r))
	}
	reply := seam.ArtifactsListReply{OK: true, Receipts: page, Total: len(matches)}
	if end < len(matches) {
		last := matches[end-1]
		reply.NextCursor = encodeCursor(last.CreatedAt, last.ID)
	}
	s.Log.Debug("artifact list", "module", "artifacts", "conversation", q.ConversationID, "family", string(q.Family),
		"query_set", needle != "", "total", len(matches), "returned", len(page), "skipped_manifests", skipped,
		"elapsed_ms", time.Since(started).Milliseconds())
	return reply
}

// clearListWarning ends a list-failure outage so the next one warns again.
func (s *Service) clearListWarning() {
	s.warnedManifest.Range(func(k, _ any) bool {
		if key, ok := k.(string); ok && strings.HasPrefix(key, "list:") {
			s.warnedManifest.Delete(k)
		}
		return true
	})
}

// noteDamagedManifests warns once per distinct cause: a manifest that cannot be
// parsed stays unreadable until someone repairs it, so repeating the WARN on
// every list would be noise, but the first one is actionable.
func (s *Service) noteDamagedManifests(skipped int, cause error) {
	key := "unknown"
	if cause != nil {
		key = cause.Error()
	}
	if _, seen := s.warnedManifest.LoadOrStore(key, true); !seen {
		s.Log.Warn("artifact records skipped: unreadable manifest", "module", "artifacts", "skipped", skipped,
			"first_cause", clip(key, 300), "action", "the listed artifact files in artifact-records are damaged; the other artifacts still list")
	}
}

// Read answers artifacts.read: every version's receipt, oldest first.
func (s *Service) Read(ctx context.Context, q seam.ArtifactsReadQuery) seam.ArtifactsReadReply {
	versions, err := s.Store.Versions(q.ID)
	if err != nil {
		code, msg := CodeStore, "The artifact record could not be read."
		switch {
		case errors.Is(err, artifact.ErrNotFound):
			code, msg = CodeNotFound, "This artifact no longer exists."
		case !validID(q.ID):
			code, msg = CodeInvalid, "That is not an artifact id."
		}
		s.Log.Debug("artifact read refused", "module", "artifacts", "id", q.ID, "code", code, "cause", err)
		return seam.ArtifactsReadReply{ID: q.ID, Receipts: []seam.ArtifactReceipt{}, Failure: failureOf(code, msg, err)}
	}
	out := make([]seam.ArtifactReceipt, 0, len(versions))
	for _, r := range versions {
		out = append(out, wire(r))
	}
	s.Log.Debug("artifact read", "module", "artifacts", "id", q.ID, "versions", len(out))
	return seam.ArtifactsReadReply{OK: true, ID: q.ID, Receipts: out}
}

func encodeCursor(createdAt, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt + "|" + id))
}

func decodeCursor(c string) (createdAt time.Time, id string, ok bool, err error) {
	if c == "" {
		return time.Time{}, "", false, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", false, err
	}
	at, rest, found := strings.Cut(string(raw), "|")
	if !found || rest == "" {
		return time.Time{}, "", false, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, "", false, err
	}
	return t, rest, true, nil
}

func olderThan(createdAt, id string, afterTime time.Time, afterID string) bool {
	t, _ := time.Parse(time.RFC3339Nano, createdAt)
	if t.Equal(afterTime) {
		return id < afterID
	}
	return t.Before(afterTime)
}
