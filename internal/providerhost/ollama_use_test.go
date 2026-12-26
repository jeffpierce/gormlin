package providerhost

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Ollama that stops after its model list and before the models' facts gave one
// warning for each model.
func TestOllamaStoppingInTheMiddleOfAListingIsOneNotice(t *testing.T) {
	ctx := context.Background()
	d := newDownLog(t)
	var faults ollamaFaults
	address, stop := fakeOllama(t, "127.0.0.1:0", &faults)
	defer stop()
	host, authority, h := openDownHost(t, t.TempDir(), config.Defaults().MemoryEmbeddingOllamaURL, d)
	defer func() { _ = host.Close(ctx) }()
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	if _, err := NewEnrollmentAdmin(h, authority, host, d.log).EnrollProviderRoute(ctx,
		ollamaEnrollment(providerconfig.RouteTypeOllamaLocalProxy, "account-ollama", "local", "http://"+address), endpoint); err != nil {
		t.Fatal(err)
	}
	faults.leaving.Store(true)
	if err := listRoute(host, authority, "route-local"); err != nil {
		t.Fatalf("the list that was read is lost: %v", err)
	}
	d.wait(t, "the notice", 5*time.Second, d.has(ollamalocal.Notice))
	if got := d.problems(); len(got) != 1 || d.notices() != 1 {
		t.Fatalf("problems = %+v", got)
	}
	if facts := d.count("ollama model facts unavailable", "INFO"); facts != 3 || d.count("ollama model facts unavailable summary", "INFO") != 1 {
		t.Fatalf("%d of 3 models are in the log file: %+v", facts, d.lines())
	}
}

// The settings name a local Ollama embedder by default. Without an Ollama
// account and without a vector it made nobody set Ollama up: there is no
// notice, and so the Palace's own warnings stay warnings.
func TestOllamaNeverSetUpShowsNoNotice(t *testing.T) {
	unset := config.Defaults().MemoryEmbeddingOllamaURL
	if response, err := http.Get(unset); err == nil {
		_ = response.Body.Close()
		t.Skip("an Ollama runs on this computer")
	}
	d := newDownLog(t)
	host, authority, _ := openDownHost(t, t.TempDir(), unset, d)
	defer func() { _ = host.Close(context.Background()) }()
	// Looking whether this computer has an Ollama is no failure.
	if _, err := NewCredentialDiscovery(authority, host, d.log).Discover(context.Background(), seam.CredentialDiscoveryRequest{}); err != nil || len(d.problems()) != 0 {
		t.Fatalf("discovery: %v, %+v", err, d.problems())
	}
	recall, save := openDownPalace(t, unset, d)
	recall()
	save("spare-key")
	d.wait(t, "the automatic embedding", 10*time.Second, func() bool { return d.count("palace automatic embedding retry", "WARN") == 1 })
	if d.has(ollamalocal.Notice)() || d.count("recall_degraded", "WARN") != 1 {
		t.Fatalf("a person without Ollama sees %+v", d.problems())
	}
}

func TestOllamaUseIsWhatTheSettingsSay(t *testing.T) {
	defaults := config.Defaults()
	made := func(model string) bool { return model == "made" }
	previous := ollamalocal.PalaceVectors.Swap(&made)
	defer ollamalocal.PalaceVectors.Store(previous)
	const usual = "localhost:11434"
	for name, row := range map[string]struct {
		change func(*config.Config)
		key    string
		palace bool
	}{
		"never set, vectors of another model": {func(*config.Config) {}, usual, false},
		"a model of the person's":             {func(c *config.Config) { c.MemoryEmbeddingModel = "chosen" }, usual, true},
		"an address of the person's":          {func(c *config.Config) { c.MemoryEmbeddingOllamaURL = "http://127.0.0.1:5000" }, "localhost:5000", true},
		"the address it left":                 {func(c *config.Config) { c.MemoryEmbeddingOllamaURL = "http://127.0.0.1:5000" }, usual, false},
		"a hosted embedder":                   {func(c *config.Config) { c.MemoryEmbeddingModel, c.MemoryEmbeddingAccountID = "chosen", "hosted" }, usual, false},
	} {
		cfg := defaults
		row.change(&cfg)
		if use := ollamaUse(config.NewAuthority(cfg, nil))(row.key); use.Palace != row.palace || use.Models {
			t.Errorf("%s: %+v", name, use)
		}
	}
	made = func(model string) bool { return model == defaults.MemoryEmbeddingModel }
	if !ollamaUse(config.NewAuthority(defaults, nil))(usual).Palace {
		t.Error("vectors of the default model do not count")
	}
}
