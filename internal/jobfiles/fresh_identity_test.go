package jobfiles

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestFreshIdentityRejectsOrphanSidecars(t *testing.T) {
	for _, folder := range []string{KindFolder("command"), KindArchiveFolder("command")} {
		for _, ext := range Sidecars {
			t.Run(folder+ext, func(t *testing.T) {
				root := t.TempDir()
				files, err := filestore.New(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				s := New(files, nil)
				if err := os.MkdirAll(filepath.Join(root, folder), 0700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, folder, "candidate"+ext)
				if err := os.WriteFile(path, []byte("retained evidence"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := s.CheckFreshIdentity("candidate"); err == nil {
					t.Fatal("fresh check ignored an orphan sidecar")
				}
				const workers = 8
				start := make(chan struct{})
				results := make(chan error, workers)
				var wg sync.WaitGroup
				for i := 0; i < workers; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						created, err := s.WriteIfAbsent(Job{ID: "candidate", Kind: "child", State: StateRunning})
						if created || err == nil {
							results <- nil
							return
						}
						results <- err
					}()
				}
				close(start)
				wg.Wait()
				close(results)
				for err := range results {
					if err == nil {
						t.Fatal("concurrent create admitted an orphaned identity")
					}
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != "retained evidence" {
					t.Fatalf("orphan evidence changed: %q %v", data, err)
				}
				if _, _, err := s.ReadRetained("candidate"); !IsMissing(err) {
					t.Fatalf("an envelope was created: %v", err)
				}
			})
		}
	}
}

func TestFreshIdentityPreservesExistingEnvelopeReplay(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	job := Job{ID: "existing", Kind: "child", State: StateRunning}
	created, err := s.WriteIfAbsent(job)
	if err != nil || !created {
		t.Fatalf("initial create: %v %v", created, err)
	}
	if err := s.WriteSidecar(job.ID, ReviewExt, map[string]string{"evidence": "preserved"}); err != nil {
		t.Fatal(err)
	}
	created, err = s.WriteIfAbsent(job)
	if err != nil || created {
		t.Fatalf("existing envelope replay changed: %v %v", created, err)
	}
	var saved map[string]string
	if err := s.ReadSidecar(job.ID, ReviewExt, &saved); err != nil || saved["evidence"] != "preserved" {
		t.Fatalf("existing sidecar changed: %v %v", saved, err)
	}
}
