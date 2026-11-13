package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	// smallDigest, when set, puts the 0.8B in /api/tags; vram is the 4B's
	// size_vram in /api/ps (-1: fully in GPU memory); smallVRAM likewise for the
	// 0.8B when smallLoaded.
	smallDigest string
	vram        int64
	smallLoaded bool
	smallVRAM   int64
	unloaded    []string
	// other is a non-decision model resident in /api/ps (empty: none), with its size_vram.
	other     string
	otherVRAM int64
	replies   map[string]string
	status    int
	mu        sync.Mutex
	bodies    map[string]map[string]any
}

const fakeBigSize, fakeSmallSize = 3756680806, 1251580313

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/version":
		_, _ = io.WriteString(w, `{"version":"`+f.version+`"}`)
	case "/api/tags", "/api/ps":
		ps := r.URL.Path == "/api/ps"
		var list []string
		if !ps {
			list = append(list, `{"name":"kev:0.8b-q8_0","model":"kev:0.8b-q8_0","digest":"a2f4"}`)
		}
		vram := f.vram
		if vram < 0 {
			vram = fakeBigSize
		}
		if f.digest != "" {
			list = append(list, `{"name":"jeffrpierce/gormlin-router:4b-q4_k_m","model":"jeffrpierce/gormlin-router:4b-q4_k_m","digest":"`+f.digest+`","size":`+strconv.Itoa(fakeBigSize)+`,"size_vram":`+strconv.FormatInt(vram, 10)+`}`)
		}
		if f.smallDigest != "" && (!ps || f.smallLoaded) {
			list = append(list, `{"name":"jeffrpierce/gormlin-router:0.8b-q8_0","model":"jeffrpierce/gormlin-router:0.8b-q8_0","digest":"`+f.smallDigest+`","size":`+strconv.Itoa(fakeSmallSize)+`,"size_vram":`+strconv.FormatInt(f.smallVRAM, 10)+`}`)
		}
		if ps && f.other != "" {
			list = append(list, `{"name":"`+f.other+`","model":"`+f.other+`","digest":"e5e5","size":639150858,"size_vram":`+strconv.FormatInt(f.otherVRAM, 10)+`}`)
		}
		_, _ = io.WriteString(w, `{"models":[`+strings.Join(list, ",")+`]}`)
	case "/api/generate":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.unloaded = append(f.unloaded, fmt.Sprint(body["model"]))
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{}`)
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

const pinnedHex = "4d344df00d1db104bc64962e6ef11fdb2218491aa993931dc93b622634a680d5"

func clientFor(t *testing.T, f *fakeOllama) *Client {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return New(Config{BaseURL: server.URL})
}

// The tier reply below is Tev1's live answer to the project lead's remark "This will either
// blow up spectacularly, or be AMAZING." (2026-11-05 20:49): level 2 alone.
const remarkTier = `{"model":"jeffrpierce/gormlin-router:4b-q4_k_m","answers":{"tier":{"type":"score","score":2.2,"legend":{},"probabilities":{"0":0.018,"1":0.05,"2":0.644,"3":0.288},"confidence":0.64}}}`

// effortReply is a score answer over the four efforts, high the most likely.
const effortReply = `{"model":"jeffrpierce/gormlin-router:4b-q4_k_m","answers":{"effort":{"type":"score","score":2.1,"probabilities":{"0":0.07,"1":0.37,"2":0.4,"3":0.16},"confidence":0.4}}}`

func workReply(p string) string {
	return `{"model":"jeffrpierce/gormlin-router:4b-q4_k_m","answers":{"work":{"type":"noul","noul":` + p + `}},"usage":{"input_tokens":148,"output_tokens":0}}`
}

func TestDecideAsksTheWorkGateTheScoreAndTheEffortInThreeRequests(t *testing.T) {
	f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: -1, status: 200,
		replies: map[string]string{routing.WorkQuestionID: workReply("0.152"), routing.TierQuestionID: remarkTier, routing.EffortQuestionID: effortReply}}
	verdict, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic request"))
	if err != nil || verdict.Level != 0 || verdict.Gate != routing.GateWorkBelowHalf || verdict.WorkP != 0.152 ||
		verdict.P != [routing.Levels]float64{0.018, 0.05, 0.644, 0.288} || verdict.Score != 2.2 ||
		verdict.Effort != "high" || verdict.EffortP != [4]float64{0.07, 0.37, 0.4, 0.16} ||
		!verdict.ModelLoaded || verdict.TimeoutMS != routing.DecisionGPU.Timeout.Milliseconds() || verdict.Digest != routing.DecisionModelDigest || verdict.Processor != routing.ProcessorGPU {
		t.Fatalf("verdict = %+v, err = %v (work 0.152 is below the gate: level 0)", verdict, err)
	}
	if len(f.bodies) != 3 {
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
	effort := f.bodies[routing.EffortQuestionID]["questions"].(map[string]any)[routing.EffortQuestionID].(map[string]any)
	efforts, _ := effort["criteria"].([]any)
	if effort["type"] != "score" || effort["instructions"] != routing.EffortQuestionInstructions || len(efforts) != 4 || efforts[3] != routing.EffortLegend[3] {
		t.Fatalf("effort question = %v", effort)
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
		routing.WorkQuestionID: `{"answers":{"work":{"type":"noul"}}}`, routing.WorkQuestionID + " high": workReply("1.2"),
		routing.EffortQuestionID: `{"answers":{"effort":{"type":"score","probabilities":{"0":1}}}}`} {
		f.replies = map[string]string{routing.WorkQuestionID: workReply("0.9"), routing.TierQuestionID: remarkTier, routing.EffortQuestionID: effortReply}
		f.replies[strings.Fields(id)[0]] = reply
		_, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic"))
		if err == nil || err.(*routing.DecideError).Cause != routing.DeciderBadReply || !strings.Contains(err.Error(), strings.Fields(id)[0]) {
			t.Fatalf("%s reply %s: err = %v", id, reply, err)
		}
	}
}

func TestDecideFailuresAreTypedAndNeverAskAnUnpinnedModel(t *testing.T) {
	cases := map[string]*fakeOllama{
		routing.DeciderTooOld:      {version: "0.40.3", digest: pinnedHex, vram: -1},
		routing.DeciderDigestOther: {version: "0.41.0", digest: strings.Repeat("0", 64), vram: -1},
		routing.DeciderModelAbsent: {version: "0.41.0", digest: ""},
		routing.DeciderHTTPStatus:  {version: "0.40.4", digest: pinnedHex, vram: -1, status: 500, reply: `{"error":"runner crashed"}`},
		routing.DeciderBadReply:    {version: "0.40.4", digest: pinnedHex, vram: -1, status: 200, reply: `not json`},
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

const smallHex = "00324534504ca553d26a27ca96a846554454cabd0ee63b43fc655d434b4163fe"

// Which build decides follows what Ollama declares about the processor.
func TestSelectionFollowsTheProcessorOllamaDeclares(t *testing.T) {
	replies := map[string]string{routing.WorkQuestionID: workReply("0.152"), routing.TierQuestionID: remarkTier, routing.EffortQuestionID: effortReply}
	t.Run("4B fully in GPU memory is the decision model", func(t *testing.T) {
		f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: -1, smallDigest: smallHex, status: 200, replies: replies}
		status := clientFor(t, f).Status(context.Background())
		if !status.Ready || status.Model != routing.DecisionGPU.Model || status.Processor != routing.ProcessorGPU || status.SelectionWhy == "" {
			t.Fatalf("status = %+v", status)
		}
	})
	t.Run("4B on the CPU switches to the 0.8B, asks it with its own bound and unloads the 4B", func(t *testing.T) {
		f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: 0, smallDigest: smallHex, smallLoaded: true, smallVRAM: 0, status: 200, replies: replies}
		verdict, err := clientFor(t, f).Decide(context.Background(), routing.StateFromText("synthetic request"))
		if err != nil || verdict.Model != routing.DecisionCPU.Model || verdict.Digest != "sha256:"+smallHex ||
			verdict.Processor != routing.ProcessorCPU || verdict.TimeoutMS != routing.DecisionCPU.Timeout.Milliseconds() {
			t.Fatalf("verdict = %+v, err = %v", verdict, err)
		}
		for _, body := range f.bodies {
			if body["model"] != routing.DecisionCPU.Model {
				t.Fatalf("asked %v, want the 0.8B", body["model"])
			}
		}
		if len(f.unloaded) == 0 || f.unloaded[0] != routing.DecisionGPU.Model {
			t.Fatalf("unloaded = %v, want the 4B unloaded", f.unloaded)
		}
	})
	t.Run("CPU evidence with the 0.8B absent offers its Download", func(t *testing.T) {
		f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: 0, status: 200, replies: replies}
		status := clientFor(t, f).Status(context.Background())
		if status.Ready || status.Cause != routing.DeciderModelAbsent || !status.CanDownload || status.Model != routing.DecisionCPU.Model ||
			status.DownloadBytes != routing.DecisionCPU.Bytes {
			t.Fatalf("status = %+v", status)
		}
	})
	t.Run("nothing loaded: the 4B first, with the probe bound", func(t *testing.T) {
		f := &fakeOllama{version: "0.40.4", digest: "", status: 200, replies: replies}
		status := clientFor(t, f).Status(context.Background())
		if status.Model != routing.DecisionGPU.Model || status.Processor != routing.ProcessorUnknown || !status.CanDownload {
			t.Fatalf("status = %+v", status)
		}
	})
}

// Before a decision model has loaded, any resident model is the evidence.
func TestSelectionBeforeAnyDecisionModelLoadsReadsAnyResidentModel(t *testing.T) {
	cases := []struct {
		name      string
		f         *fakeOllama
		wantModel string
		wantKind  string
		wantEv    string
	}{
		{"embedding model with GPU memory: the 4B", &fakeOllama{version: "0.40.4", other: "qwen3-embedding:0.6b", otherVRAM: 639150858}, routing.DecisionGPU.Model, routing.ProcessorGPU, "qwen3-embedding:0.6b"},
		{"embedding model with none: the 0.8B, never the 4B", &fakeOllama{version: "0.40.4", other: "qwen3-embedding:0.6b"}, routing.DecisionCPU.Model, routing.ProcessorCPU, "qwen3-embedding:0.6b"},
		{"nothing resident: the 4B probe", &fakeOllama{version: "0.40.4"}, routing.DecisionGPU.Model, routing.ProcessorUnknown, ""},
	}
	for _, c := range cases {
		status := clientFor(t, c.f).Status(context.Background())
		if status.Model != c.wantModel || status.Processor != c.wantKind || !status.CanDownload || (c.wantEv != "" && !strings.Contains(status.SelectionWhy, c.wantEv)) {
			t.Errorf("%s: status = %+v", c.name, status)
		}
	}
}
