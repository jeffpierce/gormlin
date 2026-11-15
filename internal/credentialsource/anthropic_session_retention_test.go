package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

type fixtureClaudeStore struct {
	data []byte
	fail bool
}

func (s *fixtureClaudeStore) Read(context.Context) ([]byte, error) {
	if s.fail {
		return nil, credentialReadFailure(credentialReadFileLocked)
	}
	return append([]byte(nil), s.data...), nil
}
func (*fixtureClaudeStore) Locator() string { return "fixture:claude" }
func (*fixtureClaudeStore) Name() string    { return "fixture" }

type fixtureClaudeSessions struct {
	data         []byte
	baseline     [32]byte
	coordinate   credentialauthority.OAuthCoordinate
	retentionErr error
}

func (s *fixtureClaudeSessions) Load(_ credentialauthority.OAuthCoordinate, b [32]byte) ([]byte, error) {
	if b != s.baseline {
		return nil, nil
	}
	return append([]byte(nil), s.data...), nil
}
func (s *fixtureClaudeSessions) Retain(c credentialauthority.OAuthCoordinate, b [32]byte, data []byte) error {
	s.coordinate = c
	s.baseline = b
	s.data = append([]byte(nil), data...)
	return s.retentionErr
}
func fixtureClaudeDocument(token string, expiry time.Time) []byte {
	doc, _ := json.Marshal(map[string]any{"keep": "external", "claudeAiOauth": map[string]any{"accessToken": token, "refreshToken": "fixture-refresh-" + token, "expiresAt": expiry.UnixMilli()}})
	return doc
}

func TestOwnedClaudeRefreshRetainsBeforeCancellation(t *testing.T) {
	now := time.Now()
	store := &fixtureClaudeStore{data: fixtureClaudeDocument("old", now.Add(-time.Minute))}
	original := append([]byte(nil), store.data...)
	sessions := &fixtureClaudeSessions{retentionErr: errors.New("fixture publication unavailable")}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = withOAuthRetention(ctx, sessions, "source", "account", false)
	refresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		cancel()
		return fixtureClaudeDocument("rotated", now.Add(time.Hour)), "rotated", now.Add(time.Hour).UnixMilli(), nil
	}
	_, cause, _ := resolveClaudeSessionUsing(ctx, "unused", store, original, now, anthropicUseSkew, refresh)
	if cause != AnthropicSignInCancelled || !bytes.Contains(sessions.data, []byte("rotated")) {
		t.Fatal("cancellation discarded successful response")
	}
	if sessions.coordinate.AccountID != "account" || sessions.coordinate.SourceID != "source" {
		t.Fatal("retention lost exact account")
	}
	if !bytes.Equal(store.data, original) {
		t.Fatal("vendor store changed")
	}
}

func TestOwnedClaudeRefreshExternalReplacementWins(t *testing.T) {
	now := time.Now()
	store := &fixtureClaudeStore{data: fixtureClaudeDocument("old", now.Add(-time.Minute))}
	sessions := &fixtureClaudeSessions{}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	replacement := fixtureClaudeDocument("external-new", now.Add(time.Hour))
	refresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		store.data = append([]byte(nil), replacement...)
		return fixtureClaudeDocument("rotated", now.Add(time.Hour)), "rotated", 0, nil
	}
	_, cause, _ := resolveClaudeSessionUsing(ctx, "unused", store, store.data, now, anthropicUseSkew, refresh)
	if cause != claudeSourceChanged || !bytes.Equal(store.data, replacement) {
		t.Fatal("new external selection overwritten or ignored")
	}
	neverRefresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		t.Fatal("refreshed valid replacement")
		return nil, "", 0, nil
	}
	token, cause, _ := resolveClaudeSessionUsing(ctx, "unused", store, store.data, now, anthropicUseSkew, neverRefresh)
	if cause != "" || token != "external-new" {
		t.Fatal("obsolete retained result replaced new external login")
	}
}

func TestOwnedClaudeRefreshUsesRetainedDescendant(t *testing.T) {
	now := time.Now()
	external := fixtureClaudeDocument("old", now.Add(-time.Minute))
	baseline, _ := signInOAuthVersion(external)
	store := &fixtureClaudeStore{data: external}
	sessions := &fixtureClaudeSessions{baseline: baseline, data: fixtureClaudeDocument("retained", now.Add(time.Hour))}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	neverRefresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		t.Fatal("reused obsolete refresh token")
		return nil, "", 0, nil
	}
	token, cause, _ := resolveClaudeSessionUsing(ctx, "unused", store, external, now, anthropicUseSkew, neverRefresh)
	if token != "retained" || cause != "" {
		t.Fatal("retained descendant not selected")
	}
}

func TestClaudeRereadFailurePreservesUsableSnapshot(t *testing.T) {
	now := time.Now()
	original := fixtureClaudeDocument("valid", now.Add(time.Minute))
	store := &fixtureClaudeStore{fail: true}
	token, cause, _ := resolveClaudeSession(context.Background(), "unused", store, original, now, anthropicUseSkew)
	if token != "valid" || cause != "" || !bytes.Contains(original, []byte("valid")) {
		t.Fatal("fallback consumed a cleared snapshot")
	}
}

func TestClaudeRereadFailureKeepsMatchedRetainedPair(t *testing.T) {
	now := time.Now()
	observed := fixtureClaudeDocument("external-old", now.Add(-time.Minute))
	baseline, _ := signInOAuthVersion(observed)
	sessions := &fixtureClaudeSessions{baseline: baseline, data: fixtureClaudeDocument("retained", now.Add(time.Minute))}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	token, cause, _ := resolveClaudeSession(ctx, "unused", &fixtureClaudeStore{fail: true}, observed, now, anthropicUseSkew)
	if token != "retained" || cause != "" {
		t.Fatal("transient reread lost retained pair matched to this call's snapshot")
	}
}

func TestOwnedClaudeMergePreservesFreshExternalMetadata(t *testing.T) {
	external := []byte(`{"newField":true,"claudeAiOauth":{"accessToken":"old","refreshToken":"old-refresh","expiresAt":1,"scopes":["new-scope"],"unknown":{"keep":true}}}`)
	retained := []byte(`{"oldField":true,"claudeAiOauth":{"accessToken":"next","refreshToken":"next-refresh","expiresAt":9000,"scopes":["old-scope"]}}`)
	before := append([]byte(nil), external...)
	merged, err := mergeOwnedClaudeDocument(external, retained)
	if err != nil || !bytes.Contains(merged, []byte("next-refresh")) || !bytes.Contains(merged, []byte("new-scope")) || !bytes.Contains(merged, []byte("unknown")) || bytes.Contains(merged, []byte("oldField")) {
		t.Fatal("owned tuple replaced fresh surrounding fields")
	}
	if !bytes.Equal(external, before) {
		t.Fatal("external snapshot mutated")
	}
	clear(merged)
}

func TestClaudeRefreshFailureAndRereadFailureKeepMatchedUsableSession(t *testing.T) {
	for _, retained := range []bool{false, true} {
		name := "external"
		if retained {
			name = "retained"
		}
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			want := "fixture-current-access"
			external := fixtureClaudeDocument(want, now.Add(time.Minute))
			sessions := &fixtureClaudeSessions{}
			if retained {
				external = fixtureClaudeDocument("fixture-expired-external", now.Add(-time.Minute))
				sessions.baseline, _ = signInOAuthVersion(external)
				sessions.data = fixtureClaudeDocument(want, now.Add(time.Minute))
			}
			path := filepath.Join(t.TempDir(), "credentials.json")
			if err := os.WriteFile(path, external, 0600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			ctx := withCredentialReadLogContext(context.Background(), logger, "fixture-"+name)
			ctx = withOAuthRetention(ctx, sessions, "source", "account", false)
			refresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				return nil, "", 0, &oauthRefreshError{code: "fixture_refresh_failure"}
			}
			token, cause, _ := resolveClaudeSessionUsing(ctx, path, newFileSignInStore(path), external, now, anthropicUseSkew, refresh)
			if token != want || cause != "" {
				t.Fatal("joined refresh/reread failure discarded current-call usable session")
			}
			if !strings.Contains(logs.String(), "refresh_cause=fixture_refresh_failure") || !strings.Contains(logs.String(), "read_cause=file_missing") {
				t.Fatal("joined failure causes were not preserved")
			}
			if strings.Contains(logs.String(), want) {
				t.Fatal("token leaked into diagnostics")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("fallback recreated external credentials")
			}
		})
	}
}
