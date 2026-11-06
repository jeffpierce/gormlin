package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// fakeOllama answers the four endpoints the client reads, with the shapes a
// live Ollama 0.40.4 returned on 2026-11-05.
type fakeOllama struct {
	version, digest, reply string
	status                 int
	body                   map[string]any
}

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/version":
		_, _ = io.WriteString(w, `{"version":"`+f.version+`"}`)
	case "/api/tags", "/api/ps":
		tev1 := `,{"name":"tev1:0.8b","model":"tev1:0.8b","digest":"` + f.digest + `"}`
		if f.digest == "" {
			tev1 = ""
		}
		_, _ = io.WriteString(w, `{"models":[{"name":"kev:0.8b-q8_0","model":"kev:0.8b-q8_0","digest":"a2f4"}`+tev1+`]}`)
	case "/v1/systemone":
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &f.body)
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.reply)
	default:
		http.NotFound(w, r)
	}
}

const pinnedHex = "abc31fdb0bf52506cc47091145ac19c4cfb509b73a6841789324f9e32200c099"

func clientFor(t *testing.T, f *fakeOllama) *Client {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return New(Config{BaseURL: server.URL})
}

func TestDecideSendsTheDeclaredScoreQuestionAndTakesTheArgmax(t *testing.T) {
	f := &fakeOllama{version: "0.40.4", digest: pinnedHex, status: 200,
		reply: `{"model":"tev1:0.8b","answers":{"tier":{"type":"score","score":1.96,"legend":{},"probabilities":{"0":0.004,"1":0.084,"2":0.864,"3":0.048},"confidence":0.86}}}`}
	verdict, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic request"))
	if err != nil || verdict.Level != 2 || verdict.P != [routing.Levels]float64{0.004, 0.084, 0.864, 0.048} || verdict.Score != 1.96 ||
		!verdict.ModelLoaded || verdict.TimeoutMS != routing.DecisionTimeout.Milliseconds() || verdict.Digest != routing.DecisionModelDigest {
		t.Fatalf("verdict = %+v, err = %v (the argmax is level 2)", verdict, err)
	}
	question := f.body["questions"].(map[string]any)[routing.QuestionID].(map[string]any)
	criteria, _ := question["criteria"].([]any)
	if f.body["model"] != routing.DecisionModel || f.body["state"] != "synthetic request" || question["type"] != "score" ||
		question["instructions"] != routing.QuestionInstructions || len(criteria) != routing.Levels {
		t.Fatalf("request body = %v", f.body)
	}
	// The legend's array order is the level order Tev1 scores against.
	for level, text := range routing.LevelLegend {
		if criteria[level] != text {
			t.Fatalf("criteria[%d] = %v, want %q", level, criteria[level], text)
		}
	}
	// A reply missing a level is unreadable, never a guess.
	f.reply = `{"answers":{"tier":{"type":"score","probabilities":{"0":0.5,"1":0.5}}}}`
	if _, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic")); err == nil ||
		err.(*routing.DecideError).Cause != routing.DeciderBadReply {
		t.Fatalf("partial reply: err = %v", err)
	}
}

func TestDecideFailuresAreTypedAndNeverAskAnUnpinnedModel(t *testing.T) {
	cases := map[string]fakeOllama{
		routing.DeciderTooOld:      {version: "0.40.3", digest: pinnedHex},
		routing.DeciderDigestOther: {version: "0.41.0", digest: strings.Repeat("0", 64)},
		routing.DeciderModelAbsent: {version: "0.41.0", digest: ""},
		routing.DeciderHTTPStatus:  {version: "0.40.4", digest: pinnedHex, status: 500, reply: `{"error":"runner crashed"}`},
		routing.DeciderBadReply:    {version: "0.40.4", digest: pinnedHex, status: 200, reply: `not json`},
	}
	for want, fake := range cases {
		f := fake
		server := httptest.NewServer(&f)
		_, err := New(Config{BaseURL: server.URL}).Decide(context.Background(), routing.StateFromText("synthetic"))
		var typed *routing.DecideError
		if !errors.As(err, &typed) || typed.Cause != want || typed.Message == "" {
			t.Errorf("%s: err = %v", want, err)
		}
		if f.body != nil && (want == routing.DeciderTooOld || want == routing.DeciderDigestOther || want == routing.DeciderModelAbsent) {
			t.Errorf("%s: the model was asked anyway", want)
		}
		server.Close()
	}
	status := New(Config{BaseURL: "http://127.0.0.1:1"}).Status(context.Background())
	if status.Ready || status.Cause != routing.DeciderUnreachable || status.CanDownload {
		t.Fatalf("unreachable status = %+v", status)
	}
}

// The decider asks only this machine: a configured Ollama URL elsewhere is a
// typed reason, never a call.
func TestConfiguredURLMustBeThisMachine(t *testing.T) {
	for url, local := range map[string]bool{"http://localhost:11434": true, "http://127.0.0.1:11434/": true,
		"http://[::1]:11434": true, "http://gpu-box.lan:11434": false, "http://10.0.0.5:11434": false, "ftp://localhost": false} {
		if localURL(url) != local {
			t.Errorf("localURL(%q) = %v, want %v", url, !local, local)
		}
	}
	status := New(Config{URL: func(context.Context) string { return "http://gpu-box.lan:11434" }}).Status(context.Background())
	if status.Ready || status.Cause != routing.DeciderNotLocal || status.OllamaURL != "http://gpu-box.lan:11434" {
		t.Fatalf("status = %+v", status)
	}
}
