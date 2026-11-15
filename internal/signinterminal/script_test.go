package signinterminal

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentScriptsKeepExactIdentity(t *testing.T) {
	var wg sync.WaitGroup
	type result struct{ path, body string }
	paths := make(chan result, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := fmt.Sprintf("CODEX_HOME='account home %d'", i)
			path, err := Script("#!/bin/sh\n" + body + "\n")
			if err != nil {
				t.Error(err)
				return
			}
			paths <- result{path, body}
		}()
	}
	wg.Wait()
	close(paths)
	seen := map[string]bool{}
	for item := range paths {
		path := item.path
		defer Remove(path)
		if seen[path] {
			t.Fatal("shared script path")
		}
		seen[path] = true
		body, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(body), item.body) || !strings.Contains(string(body), "trap '") {
			t.Fatalf("script invalid: %s %v", body, err)
		}
	}
	if len(seen) != 20 {
		t.Fatalf("only %d scripts created", len(seen))
	}
}
