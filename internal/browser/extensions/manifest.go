package extensions

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxManifestBytes = 1 << 20
	maxIconBytes     = 256 << 10
	maxIconPixels    = 128
)

// manifest is the part of manifest.json Gormlin reads.
type manifest struct {
	Name        string            `json:"name"`
	Icons       map[string]string `json:"icons"`
	OptionsPage string            `json:"options_page"`
	OptionsUI   struct {
		Page string `json:"page"`
	} `json:"options_ui"`
}

// optionsPage is the extension's options page: options_ui.page, else
// options_page, or "" when the manifest declares neither.
func (m manifest) optionsPage() string {
	if m.OptionsUI.Page != "" {
		return m.OptionsUI.Page
	}
	return m.OptionsPage
}

// readManifest reads dir/manifest.json. A manifest Gormlin cannot read or
// parse yields an empty one (no icon, no options page): Chrome loaded the
// extension, and this only decorates its row.
func (a *Authority) readManifest(dir string) manifest {
	var m manifest
	f, err := os.Open(filepath.Join(dir, "manifest.json"))
	if err != nil {
		a.log.Info("extension manifest not read", "module", string(seam.ModuleBrowser), "error", err)
		return m
	}
	defer f.Close()
	// Chrome tolerates a UTF-8 byte order mark; so does this.
	data, err := io.ReadAll(io.LimitReader(f, maxManifestBytes))
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &m)
	}
	if err != nil {
		a.log.Info("extension manifest not read", "module", string(seam.ModuleBrowser), "error", err)
		return manifest{}
	}
	return m
}

var iconTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
	".ico": "image/x-icon", ".bmp": "image/bmp",
}

// iconDataURL is the manifest's largest icon of at most 128 px as a data: URL,
// or "" when none is declared, or when the file is unreadable, not an image
// type, or over 256 KiB (each logged at Info with its cause).
func (a *Authority) iconDataURL(dir string, m manifest) string {
	best, bestSize := "", 0
	for size, rel := range m.Icons {
		n, err := strconv.Atoi(size)
		if err == nil && n > bestSize && n <= maxIconPixels && rel != "" {
			best, bestSize = rel, n
		}
	}
	if best == "" {
		return ""
	}
	skip := func(cause string) string {
		a.log.Info("extension icon not shown", "module", string(seam.ModuleBrowser),
			"icon", best, "cause", cause)
		return ""
	}
	full := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(best, "/")))
	if rel, err := filepath.Rel(dir, full); err != nil || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return skip("the icon path leaves the extension folder")
	}
	mime, ok := iconTypes[strings.ToLower(filepath.Ext(full))]
	if !ok {
		return skip("the icon is not an image type Gormlin shows")
	}
	info, err := os.Stat(full)
	if err != nil {
		return skip(err.Error())
	}
	if info.Size() > maxIconBytes {
		return skip("the icon is " + strconv.FormatInt(info.Size(), 10) + " bytes, over the " +
			strconv.Itoa(maxIconBytes) + " byte limit")
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return skip(err.Error())
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}
