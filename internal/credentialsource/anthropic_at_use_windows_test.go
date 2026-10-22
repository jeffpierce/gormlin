//go:build windows

package credentialsource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func writeSignInFile(t *testing.T, path, token string, expires time.Time) {
	t.Helper()
	body := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d},"mcpOAuth":{"linear":{"accessToken":"unrelated"}}}`,
		token, expires.UnixMilli())
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write sign-in file: %v", err)
	}
}

func messagesRequest(t *testing.T) *http.Request {
	t.Helper()
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"https://api.anthropic.com/v1/messages", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	return request
}

func atUseHandle(path string, now time.Time) *anthropicObserverHandle {
	return &anthropicObserverHandle{path: path, sourceID: "src-1", accountID: "acct-1",
		now: func() time.Time { return now }}
}

// Ruling B: the host reads the file at use and sends whatever current token it
// holds. Rotating the file between two requests must change the header with no
// re-observation, no generation transition and no hold.
func TestSignInHandleReadsRotatedTokenAtEachUse(t *testing.T) {
	now := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), ".credentials.json")
	handle := atUseHandle(path, now)

	writeSignInFile(t, path, "sk-first", now.Add(time.Hour))
	first := messagesRequest(t)
	if err := handle.Apply(first); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if got := first.Header.Get("Authorization"); got != "Bearer sk-first" {
		t.Fatalf("first request carried %q", got)
	}

	writeSignInFile(t, path, "sk-rotated", now.Add(2*time.Hour))
	second := messagesRequest(t)
	if err := handle.Apply(second); err != nil {
		t.Fatalf("apply after rotation: %v", err)
	}
	if got := second.Header.Get("Authorization"); got != "Bearer sk-rotated" {
		t.Fatalf("the rotated token did not reach the request: %q", got)
	}
	if got := second.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
		t.Fatalf("subscription beta header was %q", got)
	}
}

// A token still valid for one minute is sent: this host cannot refresh, so the
// five-minute pre-flight margin would make the provider unavailable while the
// vendor would still accept the request.
func TestSignInHandleSendsTokenInsidePreflightMargin(t *testing.T) {
	now := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), ".credentials.json")
	writeSignInFile(t, path, "sk-nearly", now.Add(time.Minute))
	request := messagesRequest(t)
	if err := atUseHandle(path, now).Apply(request); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer sk-nearly" {
		t.Fatalf("request carried %q", got)
	}
}

func applyCause(t *testing.T, err error) (seam.Code, string) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("apply returned an untyped error: %v", err)
	}
	return typed.Code, typed.UnderlyingCause.Type
}

// Ruling B: a missing or expired file makes this one provider's routes
// unavailable with a typed cause at use.
func TestSignInHandleTypedCausesAtUse(t *testing.T) {
	now := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)
	dir := t.TempDir()

	absent := filepath.Join(dir, "absent.json")
	code, cause := applyCause(t, atUseHandle(absent, now).Apply(messagesRequest(t)))
	if cause != credentialauthority.CauseCredentialAbsent || code != seam.CodeCredentialUnavailable {
		t.Fatalf("missing file reported %s / %s", code, cause)
	}

	expired := filepath.Join(dir, "expired.json")
	writeSignInFile(t, expired, "sk-old", now.Add(-time.Minute))
	code, cause = applyCause(t, atUseHandle(expired, now).Apply(messagesRequest(t)))
	if cause != credentialauthority.CauseCredentialRejected || code != seam.CodeAuthRejected {
		t.Fatalf("expired file reported %s / %s", code, cause)
	}
}

// Ruling B: startup never holds on this source. Resolve must qualify the enrolled
// source and hand back a usable handle even when the file is absent or expired,
// so the whole activation batch is not discarded and every other provider stays
// active.
func TestSignInResolveDoesNotHoldOnFileState(t *testing.T) {
	now := time.Date(2026, 9, 21, 22, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	expired := filepath.Join(dir, "expired.json")
	writeSignInFile(t, expired, "sk-old", now.Add(-time.Minute))
	observer := &AnthropicObserver{Now: func() time.Time { return now }}
	for name, path := range map[string]string{
		"absent": filepath.Join(dir, "absent.json"), "expired": expired,
	} {
		source := signInSource()
		source.Locator.Path = path
		observed, err := observer.Resolve(context.Background(), source)
		if err != nil {
			t.Fatalf("%s file held observation: %v", name, err)
		}
		if observed.Outcome != seam.CredentialResolved || observed.Handle == nil ||
			!observed.StableIdentity || len(observed.PrivateFingerprintInput) == 0 {
			t.Fatalf("%s file produced an unusable observation", name)
		}
		if observed.ExpiresAt != nil {
			t.Fatalf("%s file claimed an expiry the authority would later fence on", name)
		}
		if observed.Subject != nil {
			t.Fatalf("%s file emitted a subject; ruling B requires no account pin", name)
		}
	}
}
