package home

import (
	"strings"
	"testing"
)

// Status pages reuse Home's frame: each must carry its own title and message
// and none of Home's address-bar keys.
func TestStatusPagesCarryTheirOwnMessage(t *testing.T) {
	cases := []struct {
		url, title, message string
		status              int
	}{
		{"gormlin://home/missing", "Local document not found", "The requested Gormlin document does not exist.", 404},
		{"gormlin://home/secure-blocked/origin_not_in_reach", "Blocked in secure tab", "This site is not in your SSO reach.", 403},
		{"gormlin://home/secure-blocked/unknown", "Blocked in secure tab", "This site is outside what this secure tab may reach.", 403},
		{"gormlin://home/secure-signed-out/", "Signed out", "You signed out. Sign in to continue. The secure page that was here was closed, and anything unsaved on it was discarded.", 200},
		{"gormlin://home/secure-signing-out/", "Signing out", "Signing out... The secure page that was here is hidden and is being closed.", 200},
		{"gormlin://home/secure-sign-out-failed/", "Sign-out not finished", "Sign-out did not finish. The secure page that was here could not be closed, so it stays hidden", 200},
	}
	for _, c := range cases {
		body, _, status := Lookup(c.url)
		page := string(body)
		if status != c.status || !strings.Contains(page, "<title>"+c.title+"</title>") || !strings.Contains(page, c.message) {
			t.Errorf("%s: status %d, title or message missing", c.url, status)
		}
		if strings.Contains(page, `aria-label="Address bar keys"`) || strings.Contains(page, "Gormlin Home") {
			t.Errorf("%s: carries Home's own content", c.url)
		}
	}
	body, _, status := Lookup("gormlin://home/")
	if page := string(body); status != 200 || !strings.Contains(page, "at sign: choose an agent") || !strings.Contains(page, "<title>Gormlin Home</title>") {
		t.Errorf("home: status %d, keys or title missing", status)
	}
}

func TestPrivateHomeRequiresPrivateContext(t *testing.T) {
	url := "gormlin://home/private/"
	if _, _, status := Lookup(url); status != 404 {
		t.Fatalf("standard context status = %d, want 404", status)
	}
	body, _, status := LookupPrivate(url)
	if page := string(body); status != 200 || !strings.Contains(page, "<title>Private Home</title>") ||
		!strings.Contains(page, `class="home-icon home-icon--private"`) {
		t.Fatalf("private Home status = %d, title or moon icon missing", status)
	}
	publicBody, _, _ := Lookup("gormlin://home/")
	if !strings.Contains(string(publicBody), homeCSS) || !strings.Contains(string(body), homeCSS) {
		t.Fatal("Home and Private Home must both embed the shared stylesheet")
	}
}
