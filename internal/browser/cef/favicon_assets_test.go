//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"strings"
	"testing"
)

func TestFaviconAssetsReplaceAndRevoke(t *testing.T) {
	first := ReplaceFaviconAsset("", []byte("bounded decoded image"))
	defer ReplaceFaviconAsset(first, nil)
	if !strings.HasPrefix(first, "gormlin://shell/assets/favicon/") || len(first) > 100 {
		t.Fatal("not a compact shell reference")
	}
	body, mime, status := shellResource(first)
	if status != 200 || mime != "image/png" || string(body) != "bounded decoded image" {
		t.Fatal("asset not resolvable through shell")
	}
	body[0] = 0
	body, _, _ = shellResource(first)
	if body[0] == 0 {
		t.Fatal("asset storage aliased resource reader")
	}
	second := ReplaceFaviconAsset(first, []byte("replacement"))
	defer ReplaceFaviconAsset(second, nil)
	if _, _, status := shellResource(first); status != 404 {
		t.Fatal("old asset survived replacement")
	}
	if ReplaceFaviconAsset(second, nil) != "" {
		t.Fatal("refusal did not clear reference")
	}
	if _, _, status := shellResource(second); status != 404 {
		t.Fatal("revoked asset still exposed")
	}
}

func TestFaviconAssetsRefuseOversize(t *testing.T) {
	if address := ReplaceFaviconAsset("", bytes.Repeat([]byte{1}, MaxFaviconImageBytes+1)); address != "" {
		t.Fatal("oversize asset admitted")
	}
}

func TestFaviconCallbackReleaseSettlesWaiter(t *testing.T) {
	faviconImages.Lock()
	channel := make(chan faviconImageResult, 1)
	faviconImages.active[999999] = channel
	faviconImages.Unlock()
	goCefFaviconImage(999999, 404, nil, 0)
	goCefFaviconReleased(999999)
	if value := <-channel; value.Status != 404 {
		t.Fatal("release replaced definitive result")
	}
	faviconImages.Lock()
	_, exists := faviconImages.active[999999]
	faviconImages.Unlock()
	if exists {
		t.Fatal("native slot retained after callback release")
	}
}
