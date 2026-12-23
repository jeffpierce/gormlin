//go:build cefsitewitness && (linux || windows)

package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

// The status of a fetched page rests on the order in which the browser reports
// its documents: each commit first, then that document's own load end.
func TestBrowserFetchCommitWitness(t *testing.T) {
	f := newSocketFixture(t)
	if f == nil {
		return
	}
	f.startAgent("fetch-commit")
	const commit = "commit"
	for to, want := range map[string][]string{
		"/refused":            {commit, "load 200", commit, "load 403"},
		"#part":               {commit, "load 200"},                            // the same document
		"/no-content":         {commit, "load 200", "load error -3"},           // aborted: the page stays
		"http://127.0.0.1:1/": {commit, "load 200", commit, "load error -312"}, // the browser's error page
	} {
		s, err := cefFetchOpener{host: f.host, log: f.b.log, wiring: f.b}.Open(f.agentCtx, f.allowed+"/goes-to?to="+url.QueryEscape(to), "")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for quiet := time.After(3 * time.Second); quiet != nil; {
			select {
			case ev := <-s.Events():
				switch ev.Kind {
				case webfetch.EventCommit:
					got = append(got, commit)
				case webfetch.EventLoadEnd:
					got = append(got, fmt.Sprint("load ", ev.Aux))
				case webfetch.EventLoadError:
					got = append(got, fmt.Sprint("load error ", ev.Aux))
				default:
					got = append(got, fmt.Sprintf("kind %d", ev.Kind))
				}
			case <-quiet:
				quiet = nil
			}
		}
		commits := 0
		for _, event := range got {
			if event == commit {
				commits++
			}
		}
		t.Logf("DRIVEN %s: %s (commits=%d)", to, strings.Join(got, ", "), s.Commits())
		if len(got) < len(want) || !slices.Equal(got[:len(want)], want) || s.Commits() != commits {
			t.Errorf("%s: events = %q with %d commits counted, want %q", to, got, s.Commits(), want)
		}
		if err := s.Close(f.ctx); err != nil {
			t.Error(err)
		}
	}
}
