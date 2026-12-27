// Package ollamalocal knows whether the Ollama service on this computer runs.
// Everything that connects to it hands a failed connection to Check. Where the
// person uses that service, a refused connection gets the cause Cause and
// Diagnostics shows one notice until Ollama answers. Where nobody uses it, the
// failure stays what it was. So a line with Cause always has its notice, and
// internal/diag writes such lines as INFO.
package ollamalocal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// Cause is the cause token of a failure the notice reports.
	Cause = diag.NoticedCause
	// Notice is the notice's title.
	Notice = "Ollama isn't running"
	// Message is what a failed request says about it.
	Message = Notice + ". Start Ollama; Gormlin reconnects by itself."

	checkEvery = 5 * time.Second
	// wsaConnRefused is Winsock's refused connection, which is not
	// syscall.ECONNREFUSED on Windows.
	wsaConnRefused syscall.Errno = 10061
)

// Use is what the person's settings use one Ollama address for.
type Use struct {
	Models bool // an enabled account sends to it
	Palace bool // the Palace embeds with it
}

func (u Use) effect() string {
	var lost []string
	if u.Models {
		lost = append(lost, "its models can't answer")
	}
	if u.Palace {
		lost = append(lost, "the Palace can't search by meaning (keyword search still works)")
	}
	return "Until it runs, " + strings.Join(lost, " and ") + ". Start Ollama; Gormlin notices by itself."
}

type service struct {
	ctx  context.Context
	log  *slog.Logger
	use  func(key string) Use
	back func(key string)
	mu   sync.Mutex
	down map[string]bool // the services follow is checking
}

var host atomic.Pointer[service]

// Watch starts the notices of this host. use reads the settings: it is asked
// at each refused connection and at each check of an outage. back is called
// when the service with that Key answers again.
func Watch(ctx context.Context, log *slog.Logger, use func(key string) Use, back func(key string)) {
	host.Store(&service{ctx: ctx, log: log, use: use, back: back, down: map[string]bool{}})
}

// PalaceVectors reports whether the Palace holds a vector the model made. The
// Palace sets it (internal/palace embedding_config.go).
var PalaceVectors atomic.Pointer[func(model string) bool]

// Check returns err unchanged unless it is a refused connection to a local
// service the person uses as Ollama. Then Is is true for it, and the notice is
// up.
func Check(address string, err error) error {
	s, key := host.Load(), Key(address)
	var errno syscall.Errno
	if s == nil || key == "" || Is(err) || !errors.As(err, &errno) || errno != syscall.ECONNREFUSED && errno != wsaConnRefused ||
		s.ctx.Err() != nil || s.use(key) == (Use{}) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.down[key] {
		s.down[key] = true
		go s.follow(key, address)
	}
	return fmt.Errorf("%w: %w", diag.ErrNoticed, err)
}

// Is reports whether err is a failure the notice reports: an error from Check,
// or a typed error that carries Cause.
func Is(err error) bool {
	var typed seam.TypedError
	return errors.Is(err, diag.ErrNoticed) || errors.As(err, &typed) && typed.UnderlyingCause.Type == Cause
}

// Key names the local service behind address: localhost, 127.0.0.1 and ::1 on
// one port are one service. It is empty for an address on another computer.
func Key(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	ip := net.ParseIP(u.Hostname())
	if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return "localhost:" + port
}

// follow shows the notice, in the words the settings call for at each check,
// until Ollama answers or nothing uses the service any more.
func (s *service) follow(key, address string) {
	notice, since := Cause+"@"+key, time.Now()
	attrs := []any{"module", string(seam.ModuleProviderOllama), diag.KeyNotice, notice, "address", key}
	end := func(msg string) {
		diag.LogDurable(s.log, msg, append(attrs, "outage_ms", time.Since(since).Milliseconds())...)
		s.mu.Lock()
		delete(s.down, key)
		s.mu.Unlock()
	}
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for shown := (Use{}); ; {
		use := s.use(key)
		if use == (Use{}) {
			end("Ollama's notice ended: no setting uses this address")
			return
		}
		if answers(s.ctx, address) {
			end("Ollama is running again")
			s.back(key)
			return
		}
		if s.ctx.Err() != nil {
			return
		}
		if use != shown {
			s.log.Warn(Notice, append(attrs, "cause", use.effect(), "models", use.Models, "palace", use.Palace)...)
			shown = use
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

var client = &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// answers reports whether Ollama itself answers at address: HTTP 200 with its
// version. Another program on that port is not Ollama.
func answers(ctx context.Context, address string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	request.URL.Path, request.URL.RawQuery = "/api/version", ""
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	var reply struct {
		Version string `json:"version"`
	}
	return response.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&reply) == nil && reply.Version != ""
}
