//go:build windows && !ceftrustedinput && !cefcallhome

package cef

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsBootstrapWithoutSandboxFailsClosed(t *testing.T) {
	rc, err := Bootstrap(t.TempDir())
	if rc != -1005 || !errors.Is(err, ErrEngineMissing) || !strings.Contains(err.Error(), "sandbox services are unavailable") {
		t.Fatalf("standalone production Bootstrap: rc=%d err=%v, want missing sandbox services", rc, err)
	}
}
