//go:build ceftrustedinput && cefuninstallwitness && windows

package cef

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/extensions"
)

const (
	extUninstallWitnessRootEnv   = "GORMLIN_CEF_UNINSTALL_WITNESS_ROOT"
	extUninstallWitnessActionEnv = "GORMLIN_CEF_UNINSTALL_WITNESS_ACTION"
	extUninstallWitnessExpected  = "GORMLIN_CEF_UNINSTALL_WITNESS_EXPECT_RESULT"
)

func TestExtensionUninstallNativeConfirmationWitness(t *testing.T) {
	root := os.Getenv(extUninstallWitnessRootEnv)
	if root == "" {
		t.Fatal(extUninstallWitnessRootEnv + " must name a scratch directory")
	}
	action := os.Getenv(extUninstallWitnessActionEnv)
	if action != "confirm" && action != "cancel" {
		t.Fatal(extUninstallWitnessActionEnv + " must be confirm or cancel")
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), extUninstallTimeout+time.Minute)
	defer cancel()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	host, err := Start(ctx, Options{
		Title: "Gormlin Extension Uninstall Witness", CachePath: filepath.Join(root, "profile"),
		LogPath: filepath.Join(root, "cef.log"), Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := host.Shutdown(shutdown); err != nil {
			t.Errorf("shutdown witness host: %v", err)
		}
	}()
	shell, err := host.CreateShellWindow("about:blank", Rect{W: 1024, H: 768}, true)
	if err != nil {
		t.Fatal(err)
	}
	waitLoadEnd(t, host, shell)
	owner, err := host.NativeWindowHandle()
	if err != nil {
		t.Fatal(err)
	}

	fixture := filepath.Join(root, "extension")
	if err := os.MkdirAll(fixture, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{
		"manifest_version": 3, "name": "Gormlin Uninstall Witness", "version": "1.0.0",
		"description": "Scratch extension used only to witness Chrome's native uninstall confirmation.",
	})
	if err := os.WriteFile(filepath.Join(fixture, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	authority, err := extensions.New(ctx, extensions.Config{
		Control: host, DataRoot: filepath.Join(root, "data"), Log: log,
		OpenTab: func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	installed, err := authority.InstallExtensionFolder(ctx, fixture)
	if err != nil {
		t.Fatalf("install scratch unpacked extension: %v", err)
	}
	handle, err := host.extEnsure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, err := readExtensionUninstallWitnessPresence(ctx, host, handle, installed.ID)
	if err != nil || !before.ManagementFound || !before.DOMFound {
		t.Fatalf("extension absent before uninstall witness: management_found=%t dom_found=%t err=%v", before.ManagementFound, before.DOMFound, err)
	}
	fmt.Printf("UNINSTALL_WITNESS_READY action=%s extension_id=%s profile=%s\n", action, installed.ID, filepath.Join(root, "profile"))
	type uninstallResult struct {
		cancelled bool
		err       error
	}
	done := make(chan uninstallResult, 1)
	go func() {
		cancelled, err := host.ExtensionUninstall(ctx, installed.ID)
		done <- uninstallResult{cancelled: cancelled, err: err}
	}()
	if err := invokeNativeUninstallDialog(t, owner, action); err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	result := <-done
	cancelled, err := result.cancelled, result.err
	if err != nil {
		t.Fatal(err)
	}
	witness, err := host.ReadContextEval(ctx, handle, nil,
		`JSON.stringify(window.__gormlinExtUninstallClickState?.click??null)`)
	if err != nil {
		t.Fatalf("read Remove click observation: %v", err)
	}
	if witness.Value != "null" && witness.Value != "" {
		var click struct {
			Trusted bool    `json:"trusted"`
			Button  bool    `json:"button"`
			X       float64 `json:"x"`
			Y       float64 `json:"y"`
			Target  string  `json:"target"`
		}
		if err := json.Unmarshal([]byte(witness.Value), &click); err != nil || !click.Trusted || !click.Button {
			t.Fatalf("Remove click did not hit Chrome's button: value=%s err=%v", witness.Value, err)
		}
		fmt.Printf("UNINSTALL_CLICK_WITNESS trusted=%t button=%t x=%.0f y=%.0f target=%s\n", click.Trusted, click.Button, click.X, click.Y, click.Target)
	}
	if err := assertExtensionUninstallOwnerReady(t, host, ctx, shell, owner, action); err != nil {
		t.Fatal(err)
	}
	after, err := readExtensionUninstallWitnessPresence(ctx, host, handle, installed.ID)
	if err != nil {
		t.Fatalf("read extension state after confirmation: %v", err)
	}
	wantFound := action == "cancel"
	if after.ManagementFound != wantFound || after.DOMFound != wantFound {
		t.Fatalf("extension after requested %s flow: management_found=%t dom_found=%t", action, after.ManagementFound, after.DOMFound)
	}
	if expected := os.Getenv(extUninstallWitnessExpected); expected != "" {
		wantCancelled := expected == "cancelled"
		if (expected != "cancelled" && expected != "confirmed") || cancelled != wantCancelled {
			t.Fatalf("cancelled=%t after requested %s flow (expected result %q)", cancelled, action, expected)
		}
	}
	fmt.Printf("UNINSTALL_WITNESS_RESULT action=%s extension_id=%s cancelled=%t management_found=%t dom_found=%t\n", action, installed.ID, cancelled, after.ManagementFound, after.DOMFound)
}

type extensionUninstallWitnessPresence struct {
	ManagementFound bool `json:"management_found"`
	DOMFound        bool `json:"dom_found"`
}

func readExtensionUninstallWitnessPresence(ctx context.Context, host *Host, handle Handle, id string) (extensionUninstallWitnessPresence, error) {
	quoted, err := json.Marshal(id)
	if err != nil {
		return extensionUninstallWitnessPresence{}, err
	}
	start := `(()=>{const id=` + string(quoted) + `;if(location.protocol!=='chrome:'||location.hostname!=='extensions')return JSON.stringify({error:'not_extensions_page'});if(!chrome.management?.getAll)return JSON.stringify({error:'management_api_unavailable'});const domItems=[];const visit=root=>{for(const e of root.querySelectorAll('*')){if(e.localName==='extensions-item')domItems.push(e);if(e.shadowRoot)visit(e.shadowRoot)}};visit(document);window.__gormlinUninstallWitnessState=null;try{chrome.management.getAll(items=>{window.__gormlinUninstallWitnessState={management_found:items.some(item=>item.id===id),dom_found:domItems.some(e=>e.id===id||e.getAttribute('data-id')===id)}})}catch(error){return JSON.stringify({error:String(error)})}return JSON.stringify({pending:true})})()`
	if _, err := host.ReadContextEval(ctx, handle, nil, start); err != nil {
		return extensionUninstallWitnessPresence{}, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := host.ReadContextEval(ctx, handle, nil, `JSON.stringify(window.__gormlinUninstallWitnessState??null)`)
		if err != nil {
			return extensionUninstallWitnessPresence{}, err
		}
		if result.Value != "null" {
			var state struct {
				ManagementFound bool   `json:"management_found"`
				DOMFound        bool   `json:"dom_found"`
				Error           string `json:"error"`
			}
			if err := json.Unmarshal([]byte(result.Value), &state); err != nil {
				return extensionUninstallWitnessPresence{}, err
			}
			if state.Error != "" {
				return extensionUninstallWitnessPresence{}, fmt.Errorf("Chrome extension status API: %s", state.Error)
			}
			return extensionUninstallWitnessPresence{ManagementFound: state.ManagementFound, DOMFound: state.DOMFound}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return extensionUninstallWitnessPresence{}, fmt.Errorf("Chrome extension status API did not answer within 5s")
}
