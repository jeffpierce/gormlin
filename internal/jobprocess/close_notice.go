package jobprocess

import (
	"fmt"
	"log/slog"
	"os"
)

// A diagnostic runs only after the Close result is known. Its panic must not
// replace that result or prevent later diagnostics; it is not evidence about
// the process or about resource release.
func flushCloseNotices(notices []func()) {
	for _, notice := range notices {
		func() {
			defer func() {
				if recover() != nil {
					reportCloseNoticePanic()
				}
			}()
			notice()
		}()
	}
}

func reportCloseNoticePanic() {
	defer func() {
		if recover() != nil {
			func() {
				defer func() { _ = recover() }()
				_, _ = fmt.Fprintln(os.Stderr, "job process close diagnostic panicked; close result retained")
			}()
		}
	}()
	slog.Default().Error("job process close diagnostic panicked", "module", "jobs", "effect", "close result retained")
}
