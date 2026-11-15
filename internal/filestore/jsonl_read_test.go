package filestore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
)

type failingJSONLReader struct {
	data []byte
	err  error
}

func (r *failingJSONLReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, r.err
	}
	return n, nil
}

func TestJSONLPartialReadFailureKeepsCause(t *testing.T) {
	deviceErr := errors.New("fixture device read failure")
	for _, failure := range []error{deviceErr, io.ErrUnexpectedEOF} {
		t.Run(failure.Error(), func(t *testing.T) {
			var logs bytes.Buffer
			s, err := New(t.TempDir(), slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			input := &failingJSONLReader{data: []byte("{\"n\":1}\n{\"n\":"), err: failure}
			var lines []string
			err = s.readJSONL("test.jsonl", input, func(line []byte) error {
				lines = append(lines, string(line))
				return nil
			})
			if !errors.Is(err, failure) || !strings.Contains(err.Error(), "test.jsonl line 2") {
				t.Fatalf("missing exact read cause and location: %v", err)
			}
			if fmt.Sprint(lines) != `[{"n":1}]` {
				t.Fatalf("partial record reached callback: %q", lines)
			}
			if strings.Contains(logs.String(), "torn line skipped") {
				t.Fatalf("read failure was diagnosed as torn EOF: %s", logs.String())
			}
		})
	}
}

func TestJSONLCleanEOFAndTornTail(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		torn  bool
	}{
		{"complete", "{}\n", false},
		{"empty", "", false},
		{"torn", "{}\n{", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			s, err := New(t.TempDir(), slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			err = s.readJSONL("test.jsonl", strings.NewReader(tc.input), func(line []byte) error {
				lines = append(lines, string(line))
				return nil
			})
			if err != nil || (len(lines) > 0 && lines[0] != "{}") || len(lines) != strings.Count(tc.input, "\n") {
				t.Fatalf("complete records: %q, %v", lines, err)
			}
			if strings.Contains(logs.String(), "torn line skipped") != tc.torn {
				t.Fatalf("torn status: %s", logs.String())
			}
		})
	}
}

func TestJSONLLineBoundAndCallbackCause(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	err = s.readJSONL("large.jsonl", strings.NewReader(strings.Repeat("x", MaxLineBytes+2)), func([]byte) error {
		called = true
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "line over") || called {
		t.Fatalf("line bound was not enforced: called=%v err=%v", called, err)
	}
	cause := errors.New("callback failure")
	err = s.readJSONL("test.jsonl", strings.NewReader("{}\n"), func([]byte) error { return cause })
	if !errors.Is(err, cause) {
		t.Fatalf("callback cause was not preserved: %v", err)
	}
}
