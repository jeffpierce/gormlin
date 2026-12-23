package openai

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// The live probe spends the operator's ChatGPT plan. It runs only when a
// person sets probeEnv to "send", and never in CI.
const (
	probeEnv       = "GORMLIN_SIWC_CACHE_PROBE"
	probeRootEnv   = "GORMLIN_SIWC_CACHE_PROBE_ROOT"   // Gormlin data root
	probeSourceEnv = "GORMLIN_SIWC_CACHE_PROBE_SOURCE" // only needed with more than one ChatGPT sign-in
	probeModelEnv  = "GORMLIN_SIWC_CACHE_PROBE_MODEL"  // default gpt-6.3-astra
	probeOnlyEnv   = "GORMLIN_SIWC_CACHE_PROBE_ONLY"   // variant letters to send, such as ef; default all
	probePause     = 5 * time.Second                   // the measured loop sent one request every 4 to 6 s
)

// probeToken reads the saved session through its own store. It never calls
// Refresh, so the rotating token is not used and settings.json is not written;
// the store's lock file is held for the read. No error carries the token.
func probeToken(ctx context.Context, root, source string) (string, error) {
	if _, err := os.Stat(filepath.Join(root, settingsfile.Path)); err != nil {
		return "", errors.New("no settings file in the data root named by " + probeRootEnv)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	files, err := filestore.New(root, quiet)
	if err != nil {
		return "", err
	}
	settings := settingsfile.New(files, quiet)
	if source == "" {
		var saved struct {
			Rows []struct {
				SourceID string `json:"source_id"`
			} `json:"rows"`
		}
		if _, err := settings.ReadStored("siwc_sessions", &saved); err != nil {
			return "", err
		}
		if len(saved.Rows) != 1 {
			ids := make([]string, len(saved.Rows))
			for i, row := range saved.Rows {
				ids[i] = row.SourceID
			}
			return "", errors.New("set " + probeSourceEnv + " to one of the saved ChatGPT sign-ins: " + strings.Join(ids, ", "))
		}
		source = saved.Rows[0].SourceID
	}
	session, err := credentialauthority.NewSIWCStore(&homes.Homes{Files: files, Settings: settings}).Load(ctx, source)
	if err != nil {
		return "", err
	}
	if !session.CanUseDirect() || session.AccessToken == "" {
		return "", errors.New("the saved sign-in has no direct-use token")
	}
	if left := time.Until(session.ExpiresAt); left < 10*time.Minute {
		return "", errors.New("the saved token has " + left.Round(time.Second).String() + " left and the probe never refreshes it. Gormlin renews it with the first message sent on this route after it expires; run the probe after that")
	}
	return session.AccessToken, nil
}

// TestSubscriptionPromptCacheProbe sends the same append-only loop once per
// variant and prints what OpenAI read from and wrote to its prompt cache.
func TestSubscriptionPromptCacheProbe(t *testing.T) {
	if os.Getenv(probeEnv) != "send" || os.Getenv("CI") != "" {
		t.Skip("live probe: set " + probeEnv + "=send to spend ChatGPT plan usage")
	}
	model := os.Getenv(probeModelEnv)
	if model == "" {
		model = "gpt-6.3-astra"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Minute)
	defer cancel()
	variants, err := probeVariants(model, os.Getenv(probeOnlyEnv))
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	for _, v := range variants {
		requests += len(v.bodies)
	}
	t.Logf("model %s, %d variants, %d requests, about %d input tokens in total and a few output tokens each", model, len(variants), requests, probeEstimate(variants))
	token, err := probeToken(ctx, os.Getenv(probeRootEnv), os.Getenv(probeSourceEnv))
	if err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone() // the shipped route's client: no proxy, no redirect
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for _, v := range variants {
		var input, cached int64
		for i, body := range v.bodies {
			got, err := probeSend(ctx, client, token, v, body)
			var refused *probeRefusal
			if errors.As(err, &refused) {
				t.Errorf("%s request %d refused: %v", v.name, i+1, err)
				if refused.status == http.StatusBadRequest {
					break // this variant's shape is not accepted; the others still run
				}
				return // sign-in, plan limit or outage: stop spending
			}
			if err != nil {
				t.Fatalf("%s request %d: %v", v.name, i+1, err)
			}
			t.Logf("%-40s request %d  input %6s  cached %6s  written %6s  output %4s", v.name, i+1,
				probeCount(got.InputTokens), probeCount(got.InputDetails.CachedTokens), probeCount(got.InputDetails.CacheWriteTokens), probeCount(got.OutputTokens))
			if i > 0 && got.InputTokens != nil && got.InputDetails.CachedTokens != nil {
				input, cached = input+*got.InputTokens, cached+*got.InputDetails.CachedTokens
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(probePause):
			}
		}
		if input > 0 {
			t.Logf("%-40s requests 2 and later: %d%% of input read from cache", v.name, cached*100/input)
		}
	}
}
