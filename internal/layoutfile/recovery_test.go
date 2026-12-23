package layoutfile

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkipBadSavedTabs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "layout.json")
	original := `{"version":1,"width":400,"tabs":[{"id":"bad"},{"id":"ok","url":"https://example.org"},{"url":"bad"}],"unknown":true}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l, found, err := f.Read()
	if err != nil || !found || len(l.Tabs) != 1 || l.Tabs[0].ID != "ok" || l.Width != 400 {
		t.Fatalf("read: %+v %v", l, err)
	}
	for range 2 {
		if err := f.Update(func(l *Layout) { l.Width++ }); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path + ".bak")
	if err != nil || string(b) != original {
		t.Fatalf("backup: %s %v", b, err)
	}
	if strings.Count(log.String(), "level=WARN") != 1 || !strings.Contains(log.String(), "skipped=2") {
		t.Fatal(log.String())
	}
}
