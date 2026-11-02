package compatinfo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeCred struct{}

func (fakeCred) ReferenceID() seam.CredentialReferenceID { return "ref" }
func (fakeCred) Generation() int64                       { return 1 }
func (fakeCred) AuthClass() seam.AuthClass               { return "" }
func (fakeCred) Apply(r *http.Request) error {
	r.Header.Set("Authorization", "Bearer test")
	return nil
}

func settingsFor(srv *httptest.Server, kind, price string) providerconfig.CompatSettings {
	return providerconfig.CompatSettings{SchemaVersion: providerconfig.SchemaVersion, BaseURL: srv.URL, DisplayName: "t",
		HostKind: kind, PriceSource: price}
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

const openRouterListing = `{"data":[
 {"id":"anthropic/claude-x","name":"Claude X","created":1700000000,"context_length":200000,
  "architecture":{"input_modalities":["text","image"]},
  "supported_parameters":["tools","reasoning","max_tokens"],
  "pricing":{"prompt":"0.000003","completion":"0.000015"},
  "top_provider":{"max_completion_tokens":64000}},
 {"id":"vendor/plain","name":"Plain","created":1700000001,"context_length":8192,
  "supported_parameters":["temperature"],"pricing":{"prompt":"0","completion":"0"}},
 {"id":"openrouter/auto","name":"Auto","pricing":{"prompt":"-1","completion":"-1"}},
 {"id":"vendor/bare"}]}`

func TestListOpenRouter(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "bad", 400)
			return
		}
		w.Header().Set("X-Request-Id", "req-1")
		_, _ = w.Write([]byte(openRouterListing))
	})
	got, err := ListModels(context.Background(), srv.Client(), settingsFor(srv, "openrouter", "listing"), fakeCred{})
	if err != nil || len(got.Models) != 4 || got.ProviderRequestID != "req-1" {
		t.Fatalf("list: %v %+v", err, got)
	}
	m := got.Models[0]
	if m.DisplayName != "Claude X" || *m.InputTokenLimit != 200000 || m.CreatedAt == nil ||
		*m.Capabilities.ToolCalling != true || *m.Capabilities.Reasoning != true || *m.Capabilities.OutputTokenLimit != 64000 ||
		len(m.Capabilities.InputModalities) != 2 || m.ListedPrice == nil ||
		m.ListedPrice.InputPerMillion != "3" || m.ListedPrice.OutputPerMillion != "15" {
		t.Fatalf("rich row: %+v caps=%+v price=%+v", m, m.Capabilities, m.ListedPrice)
	}
	if c := got.Models[1].Capabilities; c == nil || c.ToolCalling == nil || *c.ToolCalling || c.Reasoning != nil {
		t.Fatalf("list without tools must be false, reasoning unknown: %+v", c)
	}
	if p := got.Models[1].ListedPrice; p == nil || p.InputPerMillion != "0" {
		t.Fatalf("free price is a stated rate: %+v", p)
	}
	auto := got.Models[2]
	if auto.ID != "openrouter/auto" || auto.ListedPrice != nil || auto.Capabilities != nil {
		t.Fatalf("auto router: %+v", auto)
	}
	bare := got.Models[3]
	if bare.Capabilities != nil || bare.InputTokenLimit != nil || bare.CreatedAt != nil || bare.ListedPrice != nil {
		t.Fatalf("missing fields must stay unknown: %+v", bare)
	}
}

func TestListPriceOnlyWhenListingSource(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(openRouterListing)) })
	got, err := ListModels(context.Background(), srv.Client(), settingsFor(srv, "openrouter", compatdialect.PriceUnpriced), fakeCred{})
	if err != nil || got.Models[0].ListedPrice != nil {
		t.Fatalf("unpriced source must not set a price: %v %+v", err, got.Models[0].ListedPrice)
	}
}

func TestListFireworksAndOllama(t *testing.T) {
	fw := serve(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"accounts/fireworks/models/llama-v3p1-8b-instruct","object":"model",
 "created":1721692800,"owned_by":"fireworks","context_length":131072,"supports_chat":true,"supports_image_input":false,"supports_tools":true}]}`))
	})
	got, err := ListModels(context.Background(), fw.Client(), settingsFor(fw, "fireworks", "unpriced"), fakeCred{})
	if err != nil || len(got.Models) != 1 {
		t.Fatal(err)
	}
	m := got.Models[0]
	if m.InputTokenLimit != nil || m.Capabilities != nil || m.CreatedAt == nil || m.RemoteHost == "" {
		t.Fatalf("fireworks fields beyond the generic row must stay unknown (docs do not describe them): %+v %+v", m, m.Capabilities)
	}
	ol := serve(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-oss:120b","object":"model","created":1754000000,"owned_by":"library"}]}`))
	})
	got, err = ListModels(context.Background(), ol.Client(), settingsFor(ol, "custom", "unpriced"), fakeCred{})
	if err != nil || len(got.Models) != 1 || got.Models[0].Capabilities != nil || got.Models[0].CreatedAt == nil {
		t.Fatalf("ollama: %v %+v", err, got)
	}
}

func TestListFailuresAreTypedNeverEmpty(t *testing.T) {
	cases := []struct {
		status int
		body   string
		cause  string
	}{
		{401, `{}`, CauseCredentialRejected},
		{403, `{}`, CauseCredentialRejected},
		{402, `{}`, CausePaymentRequired},
		{429, `{}`, CauseRateLimited},
		{404, `{}`, CauseUnavailable},
		{200, `not json`, CauseInventoryInvalid},
		{200, `{"nodata":1}`, CauseInventoryInvalid},
		{200, `{"data":[]} trailing`, CauseInventoryInvalid},
	}
	for _, c := range cases {
		c := c
		t.Run(c.cause+"_"+strings.TrimSpace(http.StatusText(c.status)), func(t *testing.T) {
			if c.status == 429 && testing.Short() {
				t.Skip("429 exercises the shared retry pacing")
			}
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			got, err := ListModels(context.Background(), srv.Client(), settingsFor(srv, "custom", "unpriced"), fakeCred{})
			var typedErr *onboardingkey.Error
			if !errors.As(err, &typedErr) || typedErr.Cause != c.cause || got.Models != nil {
				t.Fatalf("want %s, got err=%v models=%v", c.cause, err, got.Models)
			}
			if c.status >= 400 && typedErr.HTTPStatus != c.status {
				t.Fatalf("status %d not kept: %d", c.status, typedErr.HTTPStatus)
			}
		})
	}
}

func TestListCapsAtModelLimit(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString(`{"data":[`)
		for i := 0; i < seam.ProviderModelLimit+10; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`{"id":"m` + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + itoa(i) + `"}`)
		}
		b.WriteString(`]}`)
		_, _ = w.Write([]byte(b.String()))
	})
	got, err := ListModels(context.Background(), srv.Client(), settingsFor(srv, "custom", "unpriced"), fakeCred{})
	if err != nil || len(got.Models) != seam.ProviderModelLimit {
		t.Fatalf("limit: %v %d", err, len(got.Models))
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}

func TestDecimalPerMillion(t *testing.T) {
	good := map[string]string{
		"0.000003": "3", "0.000015": "15", "0": "0", "0.0000001": "0.1", "3e-6": "3", "0.00000125": "1.25",
		"0.0000002": "0.2", "0.000000015": "0.015", "1": "1000000", "0.00001": "10",
	}
	for in, want := range good {
		got, err := DecimalPerMillion(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q err %v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-1", "abc", "1/3", "0.00000000000000000001", " "} {
		if got, err := DecimalPerMillion(bad); err == nil {
			t.Errorf("%q should fail, got %q", bad, got)
		}
	}
}
