package onboardinglocal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalTagsUsesCompleteSharedInventory(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"complete":  {`{"models":[{"name":"local:latest"},{"name":"remote-cloud","remote_model":"remote","remote_host":"https://ollama.com"}]}`, 2},
		"duplicate": {`{"models":[{"name":"same"},{"model":"same"}]}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/tags" {
					t.Errorf("path = %s", r.URL.Path)
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			manager := &Manager{client: server.Client()}
			models, err := manager.tags(context.Background(), server.URL)
			if tc.want == 0 {
				if err == nil || !strings.Contains(err.Error(), "invalid inventory") {
					t.Fatalf("duplicate inventory = %v, %v", models, err)
				}
				return
			}
			if err != nil || len(models) != tc.want || models[0].ID != "local:latest" || models[1].RemoteModel != "remote" {
				t.Fatalf("inventory = %v, %v", models, err)
			}
		})
	}
}
