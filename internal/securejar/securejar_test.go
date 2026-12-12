package securejar

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)

func open(t *testing.T) (*Jar, string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("secret-store tests run against Windows DPAPI; the keychain is not available to unattended tests on this platform")
	}
	root := t.TempDir()
	j, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return j, root
}

func cookie(name string, exp time.Time) Cookie {
	return Cookie{Name: name, Value: "ZZPSEUDO7731-v", Domain: "example.test", Path: "/", Secure: true,
		SameSite: 1, Priority: 2, Creation: now.Add(-time.Hour), Expires: exp}
}

func TestRoundTrip(t *testing.T) {
	j, root := open(t)
	if got, err := j.Load(now); err != nil || len(got) != 0 {
		t.Fatalf("empty Load = %v, %v", got, err)
	}
	in := []Cookie{cookie("a", now.Add(time.Hour))}
	if err := j.Save(in, now); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "secure", "cookies.sealed"))
	if bytes.Contains(raw, []byte("ZZPSEUDO7731")) {
		t.Fatal("cookie value visible on disk")
	}
	got, err := j.Load(now)
	if err != nil || len(got) != 1 || got[0].Value != "ZZPSEUDO7731-v" || !got[0].Expires.Equal(in[0].Expires) || !got[0].Secure {
		t.Fatalf("Load = %+v, %v", got, err)
	}
}

func TestSaveDropsSessionAndExpired_LoadDropsExpired(t *testing.T) {
	j, _ := open(t)
	err := j.Save([]Cookie{
		cookie("keep", now.Add(time.Hour)),
		cookie("soon", now.Add(time.Minute)),
		cookie("session", time.Time{}),
		cookie("expired", now.Add(-time.Minute)),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := j.file.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"session", "expired"} {
		if bytes.Contains(raw, []byte(`"name":"`+n+`"`)) {
			t.Fatalf("%s cookie was written to the sealed body", n)
		}
	}
	got, _ := j.Load(now)
	if len(got) != 2 {
		t.Fatalf("after Save got %d cookies, want 2 (session and expired dropped)", len(got))
	}
	for _, c := range got {
		if c.Name == "session" || c.Name == "expired" {
			t.Fatalf("%s survived Save", c.Name)
		}
	}
	got, _ = j.Load(now.Add(2 * time.Minute))
	if len(got) != 1 || got[0].Name != "keep" {
		t.Fatalf("Load later = %+v, want only keep", got)
	}
}

func TestCookieBoundNamedAndNoPartialWrite(t *testing.T) {
	j, root := open(t)
	if err := j.Save([]Cookie{cookie("old", now.Add(time.Hour))}, now); err != nil {
		t.Fatal(err)
	}
	many := make([]Cookie, MaxCookies+1)
	for i := range many {
		many[i] = cookie("c", now.Add(time.Hour))
	}
	err := j.Save(many, now)
	if err == nil || !strings.Contains(err.Error(), "10000") {
		t.Fatalf("Save(10001) = %v, want error naming 10000", err)
	}
	if got, _ := j.Load(now); len(got) != 1 || got[0].Name != "old" {
		t.Fatalf("refused Save changed stored state: %+v", got)
	}
	if ents, _ := os.ReadDir(filepath.Join(root, "secure")); len(ents) != 2 {
		t.Fatalf("secure dir has %d entries, want key + sealed only", len(ents))
	}
	if err := j.Save(many[:MaxCookies], now); err != nil {
		t.Fatalf("exactly 10000 refused: %v", err)
	}
}

// A sign-out clears the jar: nothing is left to load, the old jar refuses further use, and a jar opened again
// starts empty under a new key.
func TestClearLeavesNothingToLoad(t *testing.T) {
	j, root := open(t)
	if err := j.Save([]Cookie{cookie("a", now.Add(time.Hour))}, now); err != nil {
		t.Fatal(err)
	}
	if err := j.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "secure", "cookies.sealed")); !os.IsNotExist(err) {
		t.Fatalf("sealed jar still on disk: %v", err)
	}
	if err := j.Save([]Cookie{cookie("b", now.Add(time.Hour))}, now); err == nil {
		t.Fatal("a cleared jar took a save")
	}
	again, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Load(now); err != nil || len(got) != 0 {
		t.Fatalf("reopened jar = %v, %v", got, err)
	}
}
