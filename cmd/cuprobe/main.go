// Command cuprobe drives computer_use through the real Service and worker
// backend without the Gormlin GUI. It reads one JSON request per line on stdin
// and prints one summary line per response. It is also its own helper: the
// worker backend re-executes it with --computer-use-worker, exactly as the
// product executable is re-executed.
//
// Request lines are computeruse.Request JSON. Conveniences, all explicit:
// "window_id":"@title=<substring>" resolves against the last windows listing;
// a mutation without observation_id uses the last observation returned;
// "element_id":"@name=<substring>" or "@role=<role>" resolves against the last inspect.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--computer-use-worker" {
		if err := computeruse.RunWorker(os.Args[2], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "worker failed:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cuprobe:", err)
		os.Exit(1)
	}
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dataRoot, err := os.MkdirTemp("", "cuprobe-data-")
	if err != nil {
		return err
	}
	shots := os.Getenv("CUPROBE_SHOTS")
	if shots == "" {
		shots = dataRoot
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	backend := computeruse.NewWorkerBackend(exe, dataRoot, log)
	service, err := computeruse.New(backend, computeruse.NewIndicator(), log)
	if err != nil {
		return err
	}
	defer service.Close()
	service.SetHolders(func() []string { return []string{"probe"} })
	service.SetPromptProbe(func() string { return "" })
	owner := computeruse.Owner{OperationID: "op-probe", ConversationID: "conv-probe", AgentID: "probe", TraceID: "trace-probe"}
	done := make(chan struct{})
	defer close(done)

	var lastObs string
	var windows []computeruse.Window
	var elements []computeruse.Element
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if sleep, ok := strings.CutPrefix(line, "sleep "); ok {
			d, err := time.ParseDuration(sleep)
			if err != nil {
				return err
			}
			time.Sleep(d)
			continue
		}
		var req computeruse.Request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			return fmt.Errorf("request %q: %w", line, err)
		}
		if title, ok := strings.CutPrefix(req.WindowID, "@title="); ok {
			req.WindowID = ""
			for _, w := range windows {
				if strings.Contains(w.Title, title) {
					req.WindowID = w.ID
				}
			}
			if req.WindowID == "" {
				return fmt.Errorf("no window titled %q in the last listing", title)
			}
		}
		if name, ok := strings.CutPrefix(req.ElementID, "@name="); ok {
			req.ElementID = ""
			for _, e := range elements {
				if strings.Contains(e.Name, name) && e.Role != "frame" {
					req.ElementID = e.ID
				}
			}
			if req.ElementID == "" {
				return fmt.Errorf("no element named %q in the last inspect", name)
			}
		}
		if role, ok := strings.CutPrefix(req.ElementID, "@role="); ok {
			req.ElementID = ""
			for _, e := range elements {
				if e.Role == role {
					req.ElementID = e.ID
					break
				}
			}
			if req.ElementID == "" {
				return fmt.Errorf("no element with role %q in the last inspect", role)
			}
		}
		if req.ObservationID == "" && req.WindowID != "" {
			req.ObservationID = lastObs
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		resp, err := service.Execute(ctx, owner, done, req)
		cancel()
		n++
		if resp.Windows != nil {
			windows = resp.Windows
		}
		if resp.Elements != nil {
			elements = resp.Elements
		}
		if resp.ObservationID != "" {
			lastObs = resp.ObservationID
		}
		if len(resp.Screenshot) > 0 {
			path := filepath.Join(shots, fmt.Sprintf("shot-%02d.png", n))
			if werr := os.WriteFile(path, resp.Screenshot, 0o600); werr != nil {
				return werr
			}
			fmt.Printf("screenshot saved %s (%d bytes)\n", path, len(resp.Screenshot))
			resp.Screenshot = nil
		}
		out, _ := json.Marshal(resp)
		fmt.Printf("> %s\n< err=%v %s\n", line, err, out)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return service.Stop(context.Background(), "agent_finished")
}
