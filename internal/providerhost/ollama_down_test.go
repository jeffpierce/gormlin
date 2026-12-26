package providerhost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// downLog is the host log of one run: what the log file takes at the default
// level, and the Recent problems ring Diagnostics shows.
type downLog struct {
	mu   sync.Mutex
	out  bytes.Buffer
	ring *diag.Ring
	log  *slog.Logger
}

type downLine struct {
	Level, Msg, Decision, Cause string
	UnitKind                    string `json:"unit_kind"`
	raw                         string
}

func (d *downLog) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.out.Write(p)
}

func (d *downLog) lines() (lines []downLine) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, raw := range strings.Split(d.out.String(), "\n") {
		var fields map[string]any
		if json.Unmarshal([]byte(raw), &fields) != nil {
			continue
		}
		text := func(key string) string { value, _ := fields[key].(string); return value }
		lines = append(lines, downLine{Level: text("level"), Msg: text("msg"), Decision: text("decision"),
			Cause: text("cause"), UnitKind: text("unit_kind"), raw: raw})
	}
	return lines
}

// otherRoute is a disabled example route in the default settings. Its own
// warning has nothing to do with Ollama.
const otherRoute = "ROUTE-Q06-OPENAI-APPSERVER-001"

// problems are the lines a person would see as warnings or errors.
func (d *downLog) problems() (rows []downLine) {
	for _, line := range d.lines() {
		if (line.Level == "WARN" || line.Level == "ERROR") && !strings.Contains(line.raw, otherRoute) {
			rows = append(rows, line)
		}
	}
	return rows
}

func (d *downLog) rows() []diag.Entry {
	rows, _, _, _, _ := d.ring.Snapshot(0, 100)
	return slices.DeleteFunc(rows, func(row diag.Entry) bool { return row.Cause == "route_settings_invalid" })
}

func (d *downLog) wait(t *testing.T, what string, within time.Duration, found func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !found(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s; problems: %+v", what, within, d.problems())
		}
	}
}

func (d *downLog) has(msg string) func() bool {
	return func() bool {
		for _, line := range d.lines() {
			if line.Msg == msg {
				return true
			}
		}
		return false
	}
}

func (d *downLog) count(msg, level string) (n int) {
	for _, line := range d.lines() {
		if line.Msg == msg && line.Level == level {
			n++
		}
	}
	return n
}

// notices is how many rows Diagnostics has about Ollama not running.
func (d *downLog) notices() (n int) {
	for _, row := range d.rows() {
		if row.Message == ollamalocal.Notice {
			n++
		}
	}
	return n
}

func newDownLog(t *testing.T) *downLog {
	d := &downLog{ring: diag.NewRing()}
	handler := diag.New(slog.NewJSONHandler(d, &slog.HandlerOptions{Level: slog.LevelDebug}), diag.NewRingHandler(d.ring))
	d.log = slog.New(handler)
	previous := slog.Default()
	slog.SetDefault(d.log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	return d
}

type ollamaFaults struct {
	broken  atomic.Bool  // the model list answers HTTP 500
	leaving atomic.Bool  // it stops right after its model list
	checked atomic.Int64 // times it was asked whether it runs
}

// fakeOllama serves a signed-in Ollama with three local models and a cloud one.
func fakeOllama(t *testing.T, address string, faults *ollamaFaults) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		reply := `{}`
		switch r.URL.Path {
		case "/api/version":
			faults.checked.Add(1)
			reply = `{"version":"0.40.4"}`
		case "/api/status":
			reply = `{"cloud":{"disabled":false}}`
		case "/api/me":
			reply = `{"id":"user-1"}`
		case "/api/tags":
			if faults.leaving.Load() {
				_ = listener.Close()
			}
			if faults.broken.Load() {
				w.WriteHeader(http.StatusInternalServerError)
			}
			reply = `{"models":[{"name":"local-a:latest","model":"local-a:latest","digest":"d1","size":1},` +
				`{"name":"local-b:latest","model":"local-b:latest","digest":"d3","size":1},{"name":"local-c:latest","model":"local-c:latest","digest":"d4","size":1},` +
				`{"name":"cloud-a:cloud","model":"cloud-a:cloud","digest":"d2","size":1,"remote_model":"cloud-a","remote_host":"https://ollama.com:443"}]}`
		case "/api/embed":
			reply = `{"model":"fixture","embeddings":[[0.6,0.8]]}`
		}
		_, _ = io.WriteString(w, reply)
	})}
	server.SetKeepAlivesEnabled(false) // each request finds out for itself whether it still runs
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().String(), func() { _ = server.Close() }
}

func openDownHost(t *testing.T, root, ollama string, d *downLog) (*Resources, *config.Authority, *homes.Homes) {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(root, d.log)
	if err != nil {
		t.Fatal(err)
	}
	defaults := config.Defaults()
	defaults.MemoryEmbeddingOllamaURL = ollama
	authority, err := config.OpenAuthorityWithOptions(ctx, h, defaults, config.InitialSeedOptions{}, d.log)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := Open(ctx, Options{Homes: h, Config: authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
		RequestCodec: compatRestartCodec{}, StreamCodec: anthropic.NewSSECodec(d.log), Usage: usage.NewStore(h, d.log), Logger: d.log})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Bootstrap(ctx, resources, authority, BootstrapOptions{}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	return resources, authority, h
}

func openDownPalace(t *testing.T, ollama string, d *downLog) (recall func(), save func(string)) {
	t.Helper()
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "main", d.log)
	if err != nil {
		t.Fatal(err)
	}
	store.ConfigureEmbedding(palace.EmbeddingConfig{Revision: 1, OllamaURL: ollama, Model: "fixture", KeepAlive: "5m", TimeoutSeconds: 30})
	index := palace.NewIndexService(ctx, store)
	t.Cleanup(func() { _ = index.Close(); _ = store.Close() })
	exclusion := palace.NewAuthorityProjection(store, d.log)
	service := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), exclusion, exclusion, d.log)
	recall = func() {
		request := seam.PalaceRecallSingleRequest{Database: "main"}
		request.Query = "where the spare key is"
		if _, err := service.RecallSingle(ctx, request); err != nil {
			t.Fatalf("recall by keyword must still work: %v", err)
		}
	}
	save = func(subject string) {
		writer := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindWork, OperationID: "ollama-down-writer"})
		if _, err := store.MutateMemory(writer, seam.PalaceMemoryMutation{CommandID: "save-" + subject, Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: "the spare key is in the blue tin"}}); err != nil {
			t.Fatal(err)
		}
	}
	return recall, save
}

func listRoute(r *Resources, authority *config.Authority, id string) error {
	snapshot := authority.Current()
	for _, route := range snapshot.Config.Providers.Desired.Routes {
		if route.ID == id {
			_, err := r.ModelDiscovery.RefreshRoute(context.Background(), snapshot.Revision, modeldiscovery.RouteCoordinate{
				AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID),
				RouteGeneration:     snapshot.Config.Providers.RouteGenerations[route.ID],
				CredentialReference: seam.CredentialReferenceID(route.CredentialID)})
			return err
		}
	}
	return fmt.Errorf("route %s is not configured", id)
}

// With the Ollama app closed, Diagnostics showed six entries for one cause and
// read like an app that cannot work (2026-12-26). One outage is one notice in
// plain words; every other line about it is INFO; it clears when Ollama
// answers, with the model lists read again; and any other cause still warns.
func TestOllamaNotRunningIsOneNoticeUntilItAnswers(t *testing.T) {
	ctx := context.Background()
	d := newDownLog(t)
	root := t.TempDir()
	var faults ollamaFaults
	address, stop := fakeOllama(t, "127.0.0.1:0", &faults)
	base := "http://" + address
	// Settings may name the same service both ways; it is still one outage.
	embedder := strings.Replace(base, "127.0.0.1", "localhost", 1)

	first, authority, h := openDownHost(t, root, embedder, d)
	enroll := NewEnrollmentAdmin(h, authority, first, d.log)
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	for suffix, routeType := range map[string]string{"local": providerconfig.RouteTypeOllamaLocalProxy, "cloud": providerconfig.RouteTypeOllamaSubscriptionLocalRelay} {
		if _, err := enroll.EnrollProviderRoute(ctx, ollamaEnrollment(routeType, "account-ollama", suffix, base), endpoint); err != nil {
			t.Fatalf("enroll %s: %v", suffix, err)
		}
	}
	// Ollama stops while both routes are active: the relay's account check is
	// what meets the refused connection first.
	stop()
	for _, route := range []string{"route-local", "route-cloud"} {
		if err := listRoute(first, authority, route); err == nil || modeldiscovery.ListingFailureCause(err) != ollamalocal.Cause {
			t.Fatalf("%s with Ollama stopped: %v", route, err)
		}
	}
	d.wait(t, "the notice", 5*time.Second, d.has(ollamalocal.Notice))
	if got := d.problems(); len(got) != 1 || len(d.rows()) != 1 {
		t.Fatalf("problems = %+v, rows = %+v", got, d.rows())
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}

	// Restart with Ollama still stopped, and use everything that needs it.
	d.mu.Lock()
	d.out.Reset()
	d.mu.Unlock()
	second, authority, h := openDownHost(t, root, embedder, d)
	defer func() { _ = second.Close(ctx) }()
	recall, save := openDownPalace(t, embedder, d)
	recall()
	recall()
	save("spare-key")
	if err := credentialsource.ProbeOllamaLocalAccount(ctx, base); err == nil { // what opening Diagnostics reads
		t.Fatal("the probe reached a stopped Ollama")
	}
	d.wait(t, "the retry bound", 60*time.Second, func() bool {
		_ = listRoute(second, authority, "route-local")
		_ = listRoute(second, authority, "route-cloud") // a use of the route recovers it now
		return d.has("provider route recovery retry bound reached")()
	})
	d.wait(t, "the automatic embedding", 10*time.Second, d.has("palace automatic embedding retry"))
	d.wait(t, "the notice", 5*time.Second, d.has(ollamalocal.Notice))
	const words = "Until it runs, its models can't answer and the Palace can't search by meaning (keyword search still works). Start Ollama; Gormlin notices by itself."
	got, rows := d.problems(), d.rows()
	if len(got) != 1 || got[0].Level != "WARN" || got[0].Msg != "Ollama isn't running" || got[0].Cause != words {
		t.Fatalf("problems = %+v", got)
	}
	if len(rows) != 1 || rows[0].Message != "Ollama isn't running" || rows[0].Cause != words {
		t.Fatalf("Recent problems = %+v", rows)
	}
	attempts := 0
	for _, line := range d.lines() {
		if line.UnitKind == "provider.read.attempt" && line.Level == "INFO" && strings.Contains(line.raw, `"outcome":"failed"`) {
			attempts++
		}
	}
	// The file keeps only WARN and above by default, so each line lowered to
	// INFO has to be written whatever the level.
	for _, msg := range []string{"route model discovery failed", "provider route recovery retry bound reached", "recall_degraded", "palace automatic embedding retry"} {
		if d.count(msg, "INFO") == 0 {
			t.Fatalf("%q was dropped from the log file", msg)
		}
	}
	if attempts == 0 {
		t.Fatal("the failed reads were dropped from the log")
	}

	// Another program on the port is not Ollama, whatever it sends on to.
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, stopElsewhere := fakeOllama(t, "127.0.0.1:0", &ollamaFaults{})
	defer stopElsewhere()
	var redirected atomic.Int64
	other := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			redirected.Add(1)
		}
		http.Redirect(w, r, "http://"+elsewhere+r.URL.Path, http.StatusFound)
	})}
	go func() { _ = other.Serve(listener) }()
	d.wait(t, "the check of the other program", 10*time.Second, func() bool { return redirected.Load() > 0 })
	time.Sleep(200 * time.Millisecond)
	if d.has("Ollama is running again")() || d.notices() != 1 {
		t.Fatalf("a redirect counted as Ollama: %+v", d.rows())
	}
	_ = other.Close()

	// Ollama answers again: the notice clears and the lists are read, unasked.
	_, stop = fakeOllama(t, address, &faults)
	defer func() { stop() }()
	d.wait(t, "the re-read of the model lists", 20*time.Second, d.has("Ollama model lists read again"))
	if len(d.rows()) != 0 || len(d.problems()) != 1 || !d.has("Ollama is running again")() {
		t.Fatalf("after Ollama is back: rows = %+v, problems = %+v", d.rows(), d.problems())
	}
	for _, line := range d.lines() {
		if line.Msg == "Ollama model lists read again" && !strings.Contains(line.raw, `"routes_listed":2,"routes_not_listed":0`) {
			t.Fatalf("not every list was read: %s", line.raw)
		}
	}
	recall()

	// Another cause on the same address is still a warning.
	faults.broken.Store(true)
	if err := listRoute(second, authority, "route-local"); err == nil {
		t.Fatal("the broken list was accepted")
	}
	got = d.problems()
	warned := false
	for _, line := range got[1:] {
		warned = warned || line.Msg == "route model discovery failed" && line.Level == "WARN"
	}
	if !warned {
		t.Fatalf("an answered HTTP 500 no longer warns: %+v", got)
	}

	// A second outage is a second notice.
	stop()
	_ = listRoute(second, authority, "route-local")
	d.wait(t, "the second notice", 5*time.Second, func() bool { return d.count(ollamalocal.Notice, "WARN") == 2 && d.notices() == 1 })

	// The settings change during the outage. The Palace moves to another
	// Ollama: one row still, without the Palace.
	elsewhereURL := "http://" + elsewhere
	if _, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{MemoryEmbeddingOllamaURL: &elsewhereURL}}}); err != nil {
		t.Fatal(err)
	}
	d.wait(t, "the notice without the Palace", 10*time.Second, func() bool {
		return d.notices() == 1 && slices.ContainsFunc(d.rows(), func(row diag.Entry) bool {
			return row.Cause == "Until it runs, its models can't answer. Start Ollama; Gormlin notices by itself."
		})
	})
	// The account is switched off: nothing uses the address, so the notice
	// goes and nobody asks there again.
	if _, err := NewAccountAdmin(h, authority, second, d.log).UpdateProviderAccount(ctx, seam.ProviderAccountUpdate{
		CommandID: seam.NewOpaqueID(), AccountID: "account-ollama", Action: seam.ProviderAccountDisable}, endpoint); err != nil {
		t.Fatal(err)
	}
	d.wait(t, "the end of the notice", 10*time.Second, func() bool { return d.notices() == 0 })
	if back := d.count("Ollama is running again", "INFO"); back != 1 || d.count(ollamalocal.Notice, "WARN") != 3 {
		t.Fatalf("the notice did not go silently: %d returns, problems %+v", back, d.problems())
	}
	faults.checked.Store(0)
	_, stop = fakeOllama(t, address, &faults)
	time.Sleep(6 * time.Second)
	if checked := faults.checked.Load(); checked != 0 {
		t.Fatalf("an address nobody uses was checked %d times", checked)
	}
	// Without the notice a failure there is a warning again.
	stop()
	recall()
	if d.count("recall_degraded", "WARN") != 1 {
		t.Fatalf("no notice is shown and recall does not warn: %+v", d.problems())
	}
}
