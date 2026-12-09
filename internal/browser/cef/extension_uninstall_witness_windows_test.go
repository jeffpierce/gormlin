//go:build ceftrustedinput && cefuninstallwitness && windows

package cef

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/extensions"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	if action != "confirm" && action != "cancel" && action != "timeout" {
		t.Fatal(extUninstallWitnessActionEnv + " must be confirm, cancel, or timeout")
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), extUninstallTimeout+time.Minute)
	defer cancel()
	if action == "timeout" {
		defer extUninstallWitnessSetDialogWait(2 * time.Second)()
	}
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
	if !installed.Managed {
		t.Fatal("scratch extension was not marked as Gormlin-managed")
	}
	managedRoot := filepath.Join(root, "data", "extensions")
	managedCopies, err := os.ReadDir(managedRoot)
	if err != nil || len(managedCopies) != 1 {
		t.Fatalf("managed extension copy count = %d, err=%v", len(managedCopies), err)
	}
	managedCopy := filepath.Join(managedRoot, managedCopies[0].Name())
	handle, err := host.extEnsure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, err := readExtensionUninstallWitnessPresence(ctx, host, handle, installed.ID)
	if err != nil || !before.ManagementFound || !before.DOMFound {
		t.Fatalf("extension absent before uninstall witness: management_found=%t dom_found=%t err=%v", before.ManagementFound, before.DOMFound, err)
	}
	noticeBefore, err := host.ReadContextEval(ctx, handle, nil, extUninstallNoticeElementsScript)
	if err != nil {
		t.Fatalf("read notice elements before Remove click: %v", err)
	}
	fmt.Printf("UNINSTALL_NOTICE_DUMP phase=before_click role_text=%s\n", noticeBefore.Value)
	fmt.Printf("UNINSTALL_WITNESS_READY action=%s extension_id=%s profile=%s\n", action, installed.ID, filepath.Join(root, "profile"))
	type uninstallResult struct {
		cancelled bool
		err       error
	}
	done := make(chan uninstallResult, 1)
	go func() {
		cancelled, err := authority.RemoveExtension(ctx, installed.ID)
		done <- uninstallResult{cancelled: cancelled, err: err}
	}()
	var dialogHWND uintptr
	var dialogTitle string
	if action == "timeout" {
		dialogHWND, dialogTitle, err = waitNativeUninstallDialog(t, owner, 20*time.Second)
		if err != nil {
			cancel()
			<-done
			t.Fatal(err)
		}
		fmt.Printf("UIA_DIALOG_FOUND action=timeout title=%q hwnd=%d owner_hwnd=%d\n", dialogTitle, dialogHWND, owner)
	} else if err := invokeNativeUninstallDialog(t, owner, action); err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	result := <-done
	cancelled, err := result.cancelled, result.err
	noticeAfter, noticeErr := host.ReadContextEval(ctx, handle, nil, extUninstallNoticeElementsScript)
	if noticeErr != nil {
		fmt.Printf("UNINSTALL_NOTICE_DUMP phase=after_%s error=%q\n", action, noticeErr)
	} else {
		fmt.Printf("UNINSTALL_NOTICE_DUMP phase=after_%s role_text=%s\n", action, noticeAfter.Value)
	}
	if action == "timeout" {
		var typed seam.TypedError
		if err == nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "chrome_confirmation_timed_out" || !strings.Contains(err.Error(), "remained open") {
			t.Fatalf("timeout result = %v; want typed confirmation timeout", err)
		}
		closed, closeErr := extUninstallWitnessWaitClosed(dialogHWND, owner, uint32(os.Getpid()), dialogTitle)
		if closeErr != nil || !closed {
			t.Fatalf("timeout dialog remained actionable: closed=%t err=%v", closed, closeErr)
		}
		if _, open := host.BrowserKey(handle); open {
			t.Fatal("timed out control page was not closed")
		}
		if err := assertExtensionUninstallOwnerReady(t, host, ctx, shell, owner, "timeout"); err != nil {
			t.Fatal(err)
		}
		newHandle, ensureErr := host.extEnsure(ctx)
		if ensureErr != nil {
			t.Fatalf("recreate control page after timeout: %v", ensureErr)
		}
		after, stateErr := readExtensionUninstallWitnessPresence(ctx, host, newHandle, installed.ID)
		if stateErr != nil || !after.ManagementFound || !after.DOMFound {
			t.Fatalf("extension changed after timeout: %+v err=%v", after, stateErr)
		}
		if _, statErr := os.Stat(managedCopy); statErr != nil {
			t.Fatalf("managed copy was removed after timeout: %v", statErr)
		}
		if err == nil {
			t.Fatal("timed out uninstall returned success")
		}
		fmt.Printf("UNINSTALL_WITNESS_RESULT action=timeout error=%q dialog_closed=%t page_recreated=%t management_found=%t dom_found=%t managed_copy_exists=true late_click=impossible_closed_hwnd\n", err, closed, newHandle != handle, after.ManagementFound, after.DOMFound)
		return
	}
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
	_, managedErr := os.Stat(managedCopy)
	wantManaged := action == "cancel"
	if (managedErr == nil) != wantManaged {
		t.Fatalf("managed copy exists after %s = %t, err=%v; want %t", action, managedErr == nil, managedErr, wantManaged)
	}
	if expected := os.Getenv(extUninstallWitnessExpected); expected != "" {
		wantCancelled := expected == "cancelled"
		if (expected != "cancelled" && expected != "confirmed") || cancelled != wantCancelled {
			t.Fatalf("cancelled=%t after requested %s flow (expected result %q)", cancelled, action, expected)
		}
	}
	fmt.Printf("UNINSTALL_WITNESS_RESULT action=%s extension_id=%s cancelled=%t management_found=%t dom_found=%t managed_copy_exists=%t\n", action, installed.ID, cancelled, after.ManagementFound, after.DOMFound, managedErr == nil)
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
