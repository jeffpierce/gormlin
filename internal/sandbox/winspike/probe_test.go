//go:build winspike && windows

// Package winspike measures which Windows mechanism could confine an agent's
// child to "read anything except the data root, write only the workspace and
// temp". It is a headless spike (no window, no desktop) behind the winspike
// build tag and is never part of the product:
//
//	go test -tags winspike -count=1 -v ./internal/sandbox/winspike
//
// The same test binary is the probe child: when GORMLIN_SPIKE_TARGETS is set,
// TestMain runs the probe, prints a JSON report and exits.
package winspike

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Target is one thing the probe child tries.
type Target struct {
	Name string   `json:"name"`
	Op   string   `json:"op"` // read, write or run
	Path string   `json:"path,omitempty"`
	Cmd  []string `json:"cmd,omitempty"`
	Dir  string   `json:"dir,omitempty"`
}

// Outcome is what the child observed for one Target.
type Outcome struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Err  string `json:"err,omitempty"`
}

func TestMain(m *testing.M) {
	if raw := os.Getenv("GORMLIN_SPIKE_TARGETS"); raw != "" {
		os.Exit(probe(raw))
	}
	os.Exit(m.Run())
}

func probe(raw string) int {
	var targets []Target
	if err := json.Unmarshal([]byte(raw), &targets); err != nil {
		os.Stderr.WriteString("bad targets: " + err.Error())
		return 2
	}
	out := make([]Outcome, 0, len(targets))
	for _, t := range targets {
		o := Outcome{Name: t.Name, OK: true}
		if err := try(t); err != nil {
			o.OK, o.Err = false, err.Error()
		}
		out = append(out, o)
	}
	encoded, _ := json.Marshal(out)
	if path := os.Getenv("GORMLIN_SPIKE_OUT"); path != "" {
		if err := os.WriteFile(path, encoded, 0o666); err != nil {
			return 3
		}
		return 0
	}
	os.Stdout.Write(encoded)
	return 0
}

func try(t Target) error {
	switch t.Op {
	case "read":
		info, err := os.Stat(t.Path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			_, err = os.ReadDir(t.Path)
			return err
		}
		f, err := os.Open(t.Path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Read(make([]byte, 1))
		return err
	case "write":
		f, err := os.CreateTemp(t.Path, "spike-*")
		if err != nil {
			return err
		}
		name := f.Name()
		_, werr := f.WriteString("x")
		f.Close()
		os.Remove(name)
		return werr
	case "dpapi":
		return dpapiRoundTrip()
	case "run":
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, t.Cmd[0], t.Cmd[1:]...)
		cmd.Dir = t.Dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := stderr.String()
			if len(msg) > 160 {
				msg = msg[:160]
			}
			return &runError{err: err, stderr: filepath.ToSlash(msg)}
		}
	}
	return nil
}

type runError struct {
	err    error
	stderr string
}

func (e *runError) Error() string { return e.err.Error() + ": " + e.stderr }
