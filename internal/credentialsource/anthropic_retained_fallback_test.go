package credentialsource

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// keptClaudeSessions is a session owner that also returns its latest kept session.
type keptClaudeSessions struct{ fixtureClaudeSessions }

func (s *keptClaudeSessions) LoadLatest(credentialauthority.OAuthCoordinate) ([]byte, [32]byte, error) {
	return append([]byte(nil), s.data...), s.baseline, nil
}

func blankClaudeStore() *fixtureClaudeStore {
	return &fixtureClaudeStore{data: []byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0}}`)}
}

func noRefresh(t *testing.T) claudeRefresher {
	return func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		t.Fatal("a session that is not near expiry was refreshed")
		return nil, "", 0, nil
	}
}

// A blank external record with a kept session that is still good answers the
// request from the kept session.
func TestBlankExternalSignInUsesTheKeptSession(t *testing.T) {
	now := time.Now()
	sessions := &keptClaudeSessions{}
	sessions.data, sessions.baseline = fixtureClaudeDocument("kept", now.Add(time.Hour)), [32]byte{7}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	token, cause, _ := retainedClaudeSession(ctx, blankClaudeStore(), now, anthropicUseSkew, noRefresh(t))
	if token != "kept" || cause != "" {
		t.Fatalf("kept session not used: token=%q cause=%q", token, cause)
	}
}

// A kept session near expiry is refreshed and kept again under its baseline.
func TestBlankExternalSignInRefreshesAnExpiredKeptSession(t *testing.T) {
	now := time.Now()
	sessions := &keptClaudeSessions{}
	sessions.data, sessions.baseline = fixtureClaudeDocument("kept", now.Add(-time.Minute)), [32]byte{7}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	refresh := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		return fixtureClaudeDocument("rotated", now.Add(time.Hour)), "rotated", now.Add(time.Hour).UnixMilli(), nil
	}
	token, cause, _ := retainedClaudeSession(ctx, blankClaudeStore(), now, anthropicUseSkew, refresh)
	if token != "rotated" || cause != "" {
		t.Fatalf("expired kept session not refreshed: token=%q cause=%q", token, cause)
	}
	if !bytes.Contains(sessions.data, []byte("rotated")) || sessions.baseline != [32]byte{7} {
		t.Fatal("the refreshed session was not kept under the same baseline")
	}
}

// With nothing kept, or an owner that keeps no latest session, a blank
// external record is still no record; a refused refresh says so.
func TestBlankExternalSignInWithoutAKeptSessionIsNoRecord(t *testing.T) {
	now := time.Now()
	empty := withOAuthRetention(context.Background(), &keptClaudeSessions{}, "source", "account", false)
	if _, cause, _ := retainedClaudeSession(empty, blankClaudeStore(), now, anthropicUseSkew, noRefresh(t)); cause != AnthropicSignInNoRecord {
		t.Fatalf("nothing kept: cause=%q", cause)
	}
	plain := withOAuthRetention(context.Background(), &fixtureClaudeSessions{}, "source", "account", false)
	if _, cause, _ := retainedClaudeSession(plain, blankClaudeStore(), now, anthropicUseSkew, noRefresh(t)); cause != AnthropicSignInNoRecord {
		t.Fatalf("owner without a latest session: cause=%q", cause)
	}
	sessions := &keptClaudeSessions{}
	sessions.data = fixtureClaudeDocument("kept", now.Add(-time.Minute))
	refused := func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
		return nil, "", 0, errors.New("refused")
	}
	ctx := withOAuthRetention(context.Background(), sessions, "source", "account", false)
	if token, cause, _ := retainedClaudeSession(ctx, blankClaudeStore(), now, anthropicUseSkew, refused); token != "" || cause != AnthropicSignInRefreshFailed {
		t.Fatalf("refused refresh of a kept session: token=%q cause=%q", token, cause)
	}
}
