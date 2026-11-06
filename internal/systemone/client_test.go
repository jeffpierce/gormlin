package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// fakeOllama answers the four endpoints the client reads, with the shapes a
// live Ollama 0.40.4 returned on 2026-11-05. Each /v1/systemone request
// carries one question; replies[id] answers it (reply when absent), and
// bodies[id] records what was sent.
type fakeOllama struct {
	version, digest, reply string
	replies                map[string]string
	status                 int
	mu                     sync.Mutex
	bodies                 map[string]map[string]any
}

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/version":
		_, _ = io.WriteString(w, `{"version":"`+f.version+`"}`)
	case "/api/tags", "/api/ps":
		tev1 := `,{"name":"tev1:0.8b-q8_0","model":"tev1:0.8b-q8_0","digest":"` + f.digest + `"}`
		if f.digest == "" {
			tev1 = ""
		}
		_, _ = io.WriteString(w, `{"models":[{"name":"kev:0.8b-q8_0","model":"kev:0.8b-q8_0","digest":"a2f4"}`+tev1+`]}`)
	case "/v1/systemone":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		questions, _ := body["questions"].(map[string]any)
		id := ""
		for key := range questions {
			id += key
		}
		f.mu.Lock()
		if f.bodies == nil {
			f.bodies = map[string]map[string]any{}
		}
		f.bodies[id] = body
		f.mu.Unlock()
		reply, ok := f.replies[id]
		if !ok {
			reply = f.reply
		}
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, reply)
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

// The tier reply below is Tev1's live answer to Jeff's remark "This will either
// blow up spectacularly, or be AMAZING." (2026-11-05 20:49): level 2 alone.
const remarkTier = `{"model":"tev1:0.8b-q8_0","answers":{"tier":{"type":"score","score":2.2,"legend":{},"probabilities":{"0":0.018,"1":0.05,"2":0.644,"3":0.288},"confidence":0.64}}}`

func workReply(p string) string {
	return `{"model":"tev1:0.8b-q8_0","answers":{"work":{"type":"noul","noul":` + p + `}},"usage":{"input_tokens":148,"output_tokens":0}}`
}

func TestDecideAsksTheWorkGateAndTheScoreInTwoRequests(t *testing.T) {
	f := &fakeOllama{version: "0.40.4", digest: pinnedHex, status: 200,
		replies: map[string]string{routing.WorkQuestionID: workReply("0.152"), routing.TierQuestionID: remarkTier}}
	verdict, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic request"))
	if err != nil || verdict.Level != 0 || verdict.Gate != routing.GateWorkBelowHalf || verdict.WorkP != 0.152 ||
		verdict.P != [routing.Levels]float64{0.018, 0.05, 0.644, 0.288} || verdict.Score != 2.2 ||
		!verdict.ModelLoaded || verdict.TimeoutMS != routing.DecisionTimeout.Milliseconds() || verdict.Digest != routing.DecisionModelDigest {
		t.Fatalf("verdict = %+v, err = %v (work 0.152 is below the gate: level 0)", verdict, err)
	}
	if len(f.bodies) != 2 {
		t.Fatalf("requests = %v, want one per question", f.bodies)
	}
	for id, body := range f.bodies {
		if body["model"] != routing.DecisionModel || body["state"] != "synthetic request" || len(body["questions"].(map[string]any)) != 1 {
			t.Fatalf("request %q = %v", id, body)
		}
	}
	work := f.bodies[routing.WorkQuestionID]["questions"].(map[string]any)[routing.WorkQuestionID].(map[string]any)
	if work["type"] != "noul" || work["instructions"] != routing.WorkQuestionInstructions || work["criteria"] != nil {
		t.Fatalf("work question = %v", work)
	}
	tier := f.bodies[routing.TierQuestionID]["questions"].(map[string]any)[routing.TierQuestionID].(map[string]any)
	criteria, _ := tier["criteria"].([]any)
	if tier["type"] != "score" || tier["instructions"] != routing.TierQuestionInstructions || len(criteria) != routing.Levels {
		t.Fatalf("tier question = %v", tier)
	}
	// The legend's array order is the level order Tev1 scores against.
	for level, text := range routing.LevelLegend {
		if criteria[level] != text {
			t.Fatalf("criteria[%d] = %v, want %q", level, criteria[level], text)
		}
	}
	// Work at the gate or above: the score's argmax decides.
	f.replies[routing.WorkQuestionID] = workReply("0.5")
	if verdict, err = clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic")); err != nil ||
		verdict.Level != 2 || verdict.Gate != routing.GateScore {
		t.Fatalf("work 0.5: verdict = %+v, err = %v", verdict, err)
	}
	// A reply missing a level, or a work answer missing or out of range, is
	// unreadable, never a guess.
	for id, reply := range map[string]string{routing.TierQuestionID: `{"answers":{"tier":{"type":"score","probabilities":{"0":0.5,"1":0.5}}}}`,
		routing.WorkQuestionID: `{"answers":{"work":{"type":"noul"}}}`, routing.WorkQuestionID + " high": workReply("1.2")} {
		f.replies = map[string]string{routing.WorkQuestionID: workReply("0.9"), routing.TierQuestionID: remarkTier}
		f.replies[strings.Fields(id)[0]] = reply
		_, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic"))
		if err == nil || err.(*routing.DecideError).Cause != routing.DeciderBadReply || !strings.Contains(err.Error(), strings.Fields(id)[0]) {
			t.Fatalf("%s reply %s: err = %v", id, reply, err)
		}
	}
}

func TestDecideFailuresAreTypedAndNeverAskAnUnpinnedModel(t *testing.T) {
	cases := map[string]*fakeOllama{
		routing.DeciderTooOld:      {version: "0.40.3", digest: pinnedHex},
		routing.DeciderDigestOther: {version: "0.41.0", digest: strings.Repeat("0", 64)},
		routing.DeciderModelAbsent: {version: "0.41.0", digest: ""},
		routing.DeciderHTTPStatus:  {version: "0.40.4", digest: pinnedHex, status: 500, reply: `{"error":"runner crashed"}`},
		routing.DeciderBadReply:    {version: "0.40.4", digest: pinnedHex, status: 200, reply: `not json`},
	}
	for want, f := range cases {
		server := httptest.NewServer(f)
		_, err := New(Config{BaseURL: server.URL}).Decide(context.Background(), routing.StateFromText("synthetic"))
		var typed *routing.DecideError
		if !errors.As(err, &typed) || typed.Cause != want || typed.Message == "" {
			t.Errorf("%s: err = %v", want, err)
		}
		if f.bodies != nil && (want == routing.DeciderTooOld || want == routing.DeciderDigestOther || want == routing.DeciderModelAbsent) {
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
