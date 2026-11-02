package extensions

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// listBody asks Chrome for what chrome://extensions shows: the extensions
// (not themes or apps), enabled or not, crashed included.
const listBody = `async(cb)=>{
const l=await cb(chrome.developerPrivate,'getExtensionsInfo',{includeDisabled:true,includeTerminated:true});
return l.filter(e=>e.type==='EXTENSION').map(e=>({id:e.id,name:e.name,version:e.version,
description:e.description||'',state:e.state,path:e.path||'',
errors:(e.manifestErrors||[]).map(x=>x.message)}))}`

type chromeInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	State       string   `json:"state"`
	Path        string   `json:"path"`
	Errors      []string `json:"errors"`
}

// entry is one listed extension with what the authority needs beyond the seam
// record: where it lives and which page is its options page.
type entry struct {
	ext         seam.BrowserExtension
	path        string
	optionsPage string
}

// chromeStates are Chrome's developerPrivate.ExtensionState words.
var chromeStates = map[string]seam.BrowserExtensionState{
	"ENABLED":     seam.BrowserExtensionEnabled,
	"DISABLED":    seam.BrowserExtensionDisabled,
	"TERMINATED":  seam.BrowserExtensionTerminated,
	"BLACKLISTED": seam.BrowserExtensionBlocklisted,
}

// ListExtensions returns what chrome://extensions shows, by name.
func (a *Authority) ListExtensions(ctx context.Context) ([]seam.BrowserExtension, error) {
	entries, err := a.entries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]seam.BrowserExtension, len(entries))
	for i, e := range entries {
		out[i] = e.ext
	}
	return out, nil
}

func (a *Authority) entries(ctx context.Context) ([]entry, error) {
	raw, err := a.control.ExtensionRun(ctx, listBody)
	if err != nil {
		return nil, fmt.Errorf("listing extensions: %w", err)
	}
	var infos []chromeInfo
	if err := json.Unmarshal([]byte(raw), &infos); err != nil {
		return nil, fmt.Errorf("Chrome's extension list could not be read: %w", err)
	}
	out := make([]entry, 0, len(infos))
	for _, info := range infos {
		state, ok := chromeStates[info.State]
		if !ok {
			return nil, fmt.Errorf("Chrome reported state %q for extension %q, which Gormlin does not know", info.State, info.Name)
		}
		ext := seam.BrowserExtension{
			ID: info.ID, Name: info.Name, Version: info.Version,
			Description: info.Description, State: state,
			Managed: a.isManaged(info.Path),
		}
		if state != "enabled" {
			ext.LoadError = strings.Join(info.Errors, "; ")
		}
		page := ""
		if info.Path != "" {
			m := a.readManifest(info.Path)
			ext.IconDataURL = a.iconDataURL(info.Path, m)
			page = m.optionsPage()
		}
		ext.HasOptions = page != ""
		out = append(out, entry{ext: ext, path: info.Path, optionsPage: page})
	}
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := strings.ToLower(out[i].ext.Name), strings.ToLower(out[j].ext.Name)
		if li != lj {
			return li < lj
		}
		return out[i].ext.ID < out[j].ext.ID
	})
	return out, nil
}

func (a *Authority) find(ctx context.Context, id string) (entry, error) {
	entries, err := a.entries(ctx)
	if err != nil {
		return entry{}, err
	}
	for _, e := range entries {
		if e.ext.ID == id {
			return e, nil
		}
	}
	return entry{}, fmt.Errorf("There is no extension with id %q.", id)
}

// isManaged is true when path is under <data root>/extensions/.
func (a *Authority) isManaged(path string) bool {
	if path == "" {
		return false
	}
	rel, err := filepath.Rel(a.managed, filepath.Clean(path))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}
