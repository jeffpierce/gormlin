package home

import (
	_ "embed"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/assets"
)

//go:embed home.html
var homeTemplate string

//go:embed home.css
var homeCSS string

var homeHTML = []byte(strings.Replace(homeTemplate, "/* home-theme */", homeCSS, 1))

var (
	fontOnce sync.Once
	fonts    map[string][]byte
	fontErr  error
)

// Home's card body (its address-bar keys) sits between these markers; a status
// page keeps Home's frame and puts its message paragraph there instead.
const (
	homeBodyStart = "<!-- home-body -->"
	homeBodyEnd   = "<!-- /home-body -->"
)

func statusDocument(title, message string) []byte {
	page := string(homeHTML)
	start, end := strings.Index(page, homeBodyStart), strings.Index(page, homeBodyEnd)
	if start < 0 || end < start {
		// The embedded page is fixed at build time, so this is a packaging fault; the message still shows.
		return []byte("<!doctype html><meta charset=\"utf-8\"><title>" + title + "</title><h1>" + title + "</h1><p>" + message + "</p>")
	}
	page = page[:start] + "<p>" + message + "</p>" + page[end+len(homeBodyEnd):]
	return []byte(strings.ReplaceAll(page, "Gormlin Home", title))
}

func assetFont(pattern, key string) {
	matches, err := fs.Glob(assets.Bundle(), pattern)
	if err != nil || len(matches) != 1 {
		fontErr = fmt.Errorf("home: expected one embedded %s font, found %d", key, len(matches))
		return
	}
	fonts[key], fontErr = fs.ReadFile(assets.Bundle(), matches[0])
}

func loadFonts() {
	fontOnce.Do(func() {
		fonts = make(map[string][]byte, 2)
		assetFont("assets/Inter-400-*.ttf", "Inter-400")
		if fontErr != nil {
			return
		}
		assetFont("assets/Inter-600-*.ttf", "Inter-600")
	})
}

func isHomeHost(parsed *url.URL) bool {
	return parsed.Scheme == "gormlin" && parsed.Host == "home" && parsed.User == nil && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.RawPath == "" && parsed.Opaque == ""
}

func localNotFound() ([]byte, string, int) {
	return statusDocument("Local document not found", "The requested Gormlin document does not exist. Use Home in the toolbar to return."), "text/html; charset=utf-8", 404
}

// Lookup serves only the fixed native Home document and its fixed font URLs.
// URL fragments are client-side and therefore ignored; query strings are not.
func Lookup(rawURL string) (body []byte, mime string, status int) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !isHomeHost(parsed) {
		return localNotFound()
	}
	switch parsed.Path {
	case "", "/":
		return append([]byte(nil), homeHTML...), "text/html; charset=utf-8", 200
	case "/fonts/Inter-400.ttf", "/fonts/Inter-600.ttf":
		loadFonts()
		if fontErr != nil {
			return statusDocument("Local resource unavailable", "A packaged Home resource could not be loaded."), "text/html; charset=utf-8", 500
		}
		key := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/fonts/"), ".ttf")
		return append([]byte(nil), fonts[key]...), "font/ttf", 200
	case SecureSignedOutPath:
		return secureSignedOut()
	case SecureSigningOutPath:
		return statusDocument("Signing out", SecureSigningOutMessage), "text/html; charset=utf-8", 200
	case SecureSignOutFailedPath:
		return statusDocument("Sign-out not finished", SecureSignOutFailedMessage), "text/html; charset=utf-8", 200
	default:
		if cause, ok := strings.CutPrefix(parsed.Path, "/secure-blocked/"); ok {
			return secureBlocked(cause)
		}
		return localNotFound()
	}
}

// LookupPrivate serves Private Home only to the private request context.
func LookupPrivate(rawURL string) ([]byte, string, int) {
	parsed, err := url.Parse(rawURL)
	if err == nil && isHomeHost(parsed) && parsed.Path == "/private/" {
		body := statusDocument("Private Home", privateHomeDescription)
		return []byte(strings.Replace(string(body), `class="home-icon"`, `class="home-icon home-icon--private"`, 1)), "text/html; charset=utf-8", 200
	}
	return Lookup(rawURL)
}

const privateHomeDescription = "Private browsing keeps history, cookies and site data in memory, separate from normal browsing. Closing the last private tab clears the session."

// SecureBlockReason is the operator sentence for why a secure tab refused a
// site, for a refusal cause code (internal/sso reach causes and the native
// gate's own). The block page and the shell's notice both show it.
func SecureBlockReason(cause string) string {
	switch cause {
	case "sso_signed_out":
		return "You are not signed in to SSO; sign in under Admin, Secure browsing, to open this site."
	case "sso_config_invalid":
		return "The secure browsing settings are invalid; fix them under Admin, Secure browsing."
	case "origin_not_in_reach":
		return "This site is not in your SSO reach."
	case "origin_unreadable":
		return "The address could not be read, so it was not opened."
	case "secure_reach_unwired":
		return "Secure browsing could not check this site, so it was not opened."
	}
	return "This site is outside what this secure tab may reach."
}

// SecureSignedOutPath is the page a plain tab shows in each secure tab's place when the SSO session ends. It takes
// no cause: the page says what happened in plain words, and the code and cause are in the logs.
const SecureSignedOutPath = "/secure-signed-out/"

// SecureSignedOutURL is that page's address.
const SecureSignedOutURL = "gormlin://home" + SecureSignedOutPath

// SecureSignedOutMessage is the signed-out page's sentence.
const SecureSignedOutMessage = "You signed out. Sign in to continue. The secure page that was here was closed, and anything unsaved on it was discarded. To sign in, open Admin, Secure browsing, then open a new secure tab."

// SecureSigningOutPath is what each secure tab's place shows from the moment sign-out starts until the secure pages
// are confirmed closed. Only then does it become the signed-out page.
const SecureSigningOutPath = "/secure-signing-out/"

// SecureSigningOutURL is that page's address.
const SecureSigningOutURL = "gormlin://home" + SecureSigningOutPath

// SecureSigningOutMessage is the signing-out page's sentence.
const SecureSigningOutMessage = "Signing out... The secure page that was here is hidden and is being closed."

// SecureSignOutFailedPath is what each secure tab's place shows when sign-out could not confirm the secure pages
// closed. They stay hidden.
const SecureSignOutFailedPath = "/secure-sign-out-failed/"

// SecureSignOutFailedURL is that page's address.
const SecureSignOutFailedURL = "gormlin://home" + SecureSignOutFailedPath

// SecureSignOutFailedMessage is the failed sign-out page's sentence.
const SecureSignOutFailedMessage = "Sign-out did not finish. The secure page that was here could not be closed, so it stays hidden and no new secure tab opens. Quit and restart Gormlin to finish signing out."

func secureSignedOut() ([]byte, string, int) {
	return statusDocument("Signed out", SecureSignedOutMessage), "text/html; charset=utf-8", 200
}

// secureBlocked is the page a secure tab shows instead of an origin outside
// its reach. Only a known cause changes the text; the cause is never echoed.
func secureBlocked(cause string) ([]byte, string, int) {
	return statusDocument("Blocked in secure tab",
			SecureBlockReason(cause)+
				"<br>Use Back to return, or open the site in a normal tab if it holds no protected data."),
		"text/html; charset=utf-8", 403
}
