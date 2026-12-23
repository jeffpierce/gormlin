//go:build windows || darwin || linux

package cef

import (
	"fmt"
	"strings"
	"testing"
)

func TestContextReadbackDiagnostic(t *testing.T) {
	actual := ContextReadback{Context: PrivateContext, CachePath: "/fake/profile", SharesOtherStorage: true}
	got := fmt.Sprintf("%+v", actual)
	for _, flag := range []string{"context=private", "cache_path_empty=false", "same_expected=false", "shares_other_storage=true"} {
		if strings.Contains(got, actual.CachePath) || !strings.Contains(got, flag) {
			t.Fatal("readback leaks path or lacks isolation flags")
		}
	}
}
