package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// chromeID is the form of every Chrome extension id: 32 letters a to p.
var chromeID = regexp.MustCompile(`^[a-p]{32}$`)

func checkID(id string) error {
	if !chromeID.MatchString(id) {
		return fmt.Errorf("%q is not a Chrome extension id.", id)
	}
	return nil
}

func managementBody(call string) string {
	return `async(cb)=>{` + call + `;return null}`
}

// SetExtensionEnabled turns an extension on or off and returns it as Chrome
// now lists it.
func (a *Authority) SetExtensionEnabled(ctx context.Context, id string, enabled bool) (seam.BrowserExtension, error) {
	if err := checkID(id); err != nil {
		return seam.BrowserExtension{}, err
	}
	quoted, _ := json.Marshal(id)
	body := managementBody(fmt.Sprintf("await cb(chrome.management,'setEnabled',%s,%t)", quoted, enabled))
	if _, err := a.control.ExtensionRun(ctx, body); err != nil {
		return seam.BrowserExtension{}, err
	}
	e, err := a.find(ctx, id)
	if err != nil {
		return seam.BrowserExtension{}, err
	}
	a.log.Info("extension enabled state set", "module", string(seam.ModuleBrowser), "receipt", true,
		"id", id, "enabled", enabled, "state", e.ext.State)
	return e.ext, nil
}

// RemoveExtension uninstalls an extension and removes Gormlin's copy of it.
func (a *Authority) RemoveExtension(ctx context.Context, id string) (bool, error) {
	if err := checkID(id); err != nil {
		return false, refused(err.Error())
	}
	e, err := a.find(ctx, id)
	if err != nil {
		return false, err
	}
	cancelled, err := a.control.ExtensionUninstall(ctx, id)
	if err != nil {
		return false, err
	}
	if cancelled {
		a.log.Info("extension removal cancelled", "module", string(seam.ModuleBrowser), "receipt", true, "id", id)
		return true, nil
	}
	if e.ext.Managed {
		if err := os.RemoveAll(e.path); err != nil {
			return false, fmt.Errorf("Chrome removed the extension, but its copy at %s could not be removed: %w", e.path, err)
		}
	}
	a.log.Info("extension removed", "module", string(seam.ModuleBrowser), "receipt", true,
		"id", id, "name", e.ext.Name, "managed", e.ext.Managed)
	return false, nil
}

// OpenExtensionOptions opens the extension's options page in a browser tab.
func (a *Authority) OpenExtensionOptions(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	e, err := a.find(ctx, id)
	if err != nil {
		return err
	}
	if e.optionsPage == "" {
		return errors.New("This extension has no options page.")
	}
	return a.openTab(ctx, "chrome-extension://"+id+"/"+strings.TrimPrefix(e.optionsPage, "/"))
}

// OpenExtensionPopup opens the manifest's default popup document in a tab.
// This fallback does not dispatch a Chrome toolbar click or grant activeTab.
func (a *Authority) OpenExtensionPopup(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	e, err := a.find(ctx, id)
	if err != nil {
		return err
	}
	if e.ext.State != seam.BrowserExtensionEnabled {
		return refused("Enable the extension before opening it.")
	}
	if e.popupPage == "" {
		return refused("This extension has no default popup page available.")
	}
	return a.openTab(ctx, "chrome-extension://"+id+"/"+strings.TrimLeft(e.popupPage, "/"))
}
