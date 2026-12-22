package main

import (
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/securejar"
)

// sealedJar is the browser's view of securejar.Jar: AES-256-GCM at rest, the
// key in the OS secret store, never a plaintext fallback.
type sealedJar struct{ jar *securejar.Jar }

func openSealedJar(dataRoot string) (secureJarStore, error) {
	jar, err := securejar.Open(dataRoot)
	if err != nil {
		return nil, err
	}
	return sealedJar{jar: jar}, nil
}

func (s sealedJar) Load(now time.Time) ([]cef.SecureCookie, error) {
	saved, err := s.jar.Load(now)
	if err != nil {
		return nil, err
	}
	out := make([]cef.SecureCookie, 0, len(saved))
	for _, c := range saved {
		out = append(out, cef.SecureCookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: c.SameSite, Priority: c.Priority,
			Creation: c.Creation, Expires: c.Expires})
	}
	return out, nil
}

func (s sealedJar) Save(cookies []cef.SecureCookie, now time.Time) error {
	out := make([]securejar.Cookie, 0, len(cookies))
	for _, c := range cookies {
		out = append(out, securejar.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: c.SameSite, Priority: c.Priority,
			Creation: c.Creation, Expires: c.Expires})
	}
	return s.jar.Save(out, now)
}

func (s sealedJar) Clear() error { return s.jar.Clear() }
