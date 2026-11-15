package secretstore

import (
	"github.com/zalando/go-keyring"
	"runtime"
	"testing"
)

func TestProtectedVersionsPreservePriorMaterial(t *testing.T) {
	if runtime.GOOS != "windows" {
		keyring.MockInit()
		useGoKeyringForTest()
	}
	prior, err := ProtectVersion("fixture-shared-coordinate", []byte("fixture-old"))
	if err != nil {
		t.Fatal(err)
	}
	defer Delete(prior)
	next, err := ProtectVersion("fixture-shared-coordinate", []byte("fixture-new"))
	if err != nil {
		t.Fatal(err)
	}
	if prior == next {
		t.Fatal("replacement reused a published reference")
	}
	if err := Delete(next); err != nil {
		t.Fatal(err)
	}
	plain, _, err := Unprotect(prior)
	if err != nil || string(plain) != "fixture-old" {
		t.Fatal("discarding replacement changed prior material")
	}
}
