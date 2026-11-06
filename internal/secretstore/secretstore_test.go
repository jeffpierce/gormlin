package secretstore

import (
	"runtime"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestRoundTrip(t *testing.T) {
	if runtime.GOOS != "windows" {
		keyring.MockInit()
		useGoKeyringForTest()
	}
	wire, err := Protect("t1", []byte("sk-secret"))
	if err != nil || !IsProtected(wire) || wire == "sk-secret" {
		t.Fatalf("protect: %q %v", wire, err)
	}
	plain, prot, err := Unprotect(wire)
	if err != nil || !prot || string(plain) != "sk-secret" {
		t.Fatalf("unprotect: %q %v %v", plain, prot, err)
	}
	if err := Delete(wire); err != nil {
		t.Fatal(err)
	}
	plain, prot, _ = Unprotect("plain-value")
	if prot || string(plain) != "plain-value" {
		t.Fatal("plaintext must pass through")
	}
}
