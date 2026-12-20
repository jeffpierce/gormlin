//go:build windows

package defaultbrowser

// Windows registration follows Microsoft's "Registering an Application for
// Default Programs" model, all under HKCU so it needs no administrator rights:
//
//	HKCU\Software\Classes\<ProgId>                              the document/URL class (shell\open\command)
//	HKCU\Software\Clients\StartMenuInternet\<App>               the browser client + Capabilities
//	HKCU\Software\Clients\StartMenuInternet\<App>\Capabilities  URLAssociations (http, https), FileAssociations (.htm, .html)
//	HKCU\Software\RegisteredApplications  <App> = path to Capabilities
//
// https://learn.microsoft.com/windows/win32/shell/default-programs
// https://learn.microsoft.com/windows/win32/shell/start-menu-internet
//
// Windows 10/11 will not let an application make itself the default: only the
// user's choice in Settings writes the hashed UserChoice key. The documented
// deep link ms-settings:defaultapps?registeredAppUser=<App> opens Settings on
// Gormlin's page, and the state is read back from UserChoice.
// https://learn.microsoft.com/windows/apps/develop/launch/launch-settings-app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	clientsRoot  = `Software\Clients\StartMenuInternet\`
	classesRoot  = `Software\Classes\`
	registeredKV = `Software\RegisteredApplications`
	userChoice   = `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\%s\UserChoice`
)

func progID() string { return identity() + "HTML" }

const (
	displayName = "Gormlin"
	description = "Gormlin, an agent workbench with a built-in web browser"
)

// Register writes the HKCU registration. It is idempotent: each value is read
// first and only written when it differs, so a normal boot does not churn the
// registry. The open command carries the data root, because the single-instance
// owner is per root and the process the OS launches must reach the same one.
func Register(executable, dataRoot string) (Registration, error) {
	if strings.TrimSpace(executable) == "" {
		return Registration{}, errors.New("defaultbrowser: registration needs this host's executable path")
	}
	command := `"` + executable + `"`
	if root := strings.TrimSpace(dataRoot); root != "" {
		command += ` --data-root "` + root + `"`
	}
	command += ` "%1"`
	app, class := clientsRoot+identity(), classesRoot+progID()
	caps := app + `\Capabilities`
	values := []struct{ key, name, value string }{
		{class, "", "Gormlin HTML Document"},
		{class, "URL Protocol", ""},
		{class + `\DefaultIcon`, "", executable + ",0"},
		// Windows names a ProgId's application from this subkey (Settings,
		// Open with, AssocQueryString); without it Gormlin has no name there.
		{class + `\Application`, "ApplicationName", displayName},
		{class + `\Application`, "ApplicationDescription", description},
		{class + `\Application`, "ApplicationIcon", executable + ",0"},
		{class + `\shell\open\command`, "", command},
		{app, "", identity()},
		{app + `\DefaultIcon`, "", executable + ",0"},
		{app + `\shell\open\command`, "", `"` + executable + `"`},
		{caps, "ApplicationName", displayName},
		{caps, "ApplicationDescription", description},
		{caps, "ApplicationIcon", executable + ",0"},
		{caps + `\URLAssociations`, "http", progID()},
		{caps + `\URLAssociations`, "https", progID()},
		{caps + `\FileAssociations`, ".htm", progID()},
		{caps + `\FileAssociations`, ".html", progID()},
		{registeredKV, identity(), caps},
	}
	out := Registration{Where: `HKCU\` + app}
	for _, v := range values {
		changed, err := setString(v.key, v.name, v.value)
		if err != nil {
			return out, fmt.Errorf("defaultbrowser: write HKCU\\%s: %w", v.key, err)
		}
		out.Changed = out.Changed || changed
	}
	return out, nil
}

// Unregister removes everything Register wrote. A missing key is not an error.
func Unregister() error {
	var errs []error
	for _, key := range []string{clientsRoot + identity(), classesRoot + progID()} {
		errs = append(errs, deleteTree(key))
	}
	reg, err := registry.OpenKey(registry.CURRENT_USER, registeredKV, registry.SET_VALUE)
	if err == nil {
		if err = reg.DeleteValue(identity()); err != nil && !errors.Is(err, registry.ErrNotExist) {
			errs = append(errs, err)
		}
		reg.Close()
	} else if !errors.Is(err, registry.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Read observes the registration and the user's current http/https choice.
func Read(ctx context.Context) State {
	state := newState("windows", seam.DefaultBrowserSettingsConfirm)
	if err := ctxErr(ctx); err != nil {
		state.Cause = err.Error()
		return state
	}
	if app, err := getString(registeredKV, identity()); err == nil && app != "" {
		_, cmdErr := getString(clientsRoot+identity()+`\shell\open\command`, "")
		state.Registered = cmdErr == nil
	}
	https, httpsErr := getString(fmt.Sprintf(userChoice, "https"), "ProgId")
	http, httpErr := getString(fmt.Sprintf(userChoice, "http"), "ProgId")
	if https != "" {
		name, err := applicationName(https)
		if err != nil {
			state.Cause = fmt.Sprintf("default_browser_unnamed: Windows has no application name for the default handler %q: %v", https, err)
		}
		state.Handler = name
	}
	if errors.Is(httpsErr, registry.ErrNotExist) && errors.Is(httpErr, registry.ErrNotExist) {
		state.Cause = "no_user_choice_recorded: Windows has not recorded a default browser choice yet"
	} else if httpsErr != nil && !errors.Is(httpsErr, registry.ErrNotExist) {
		state.Cause = "user_choice_unreadable: " + httpsErr.Error()
	}
	if httpErr != nil && !errors.Is(httpErr, registry.ErrNotExist) {
		state.Cause = "user_choice_unreadable: HTTP: " + httpErr.Error()
	} else if http != https && state.Cause == "" {
		state.Cause = fmt.Sprintf("split_browser_associations: HTTP uses %q; HTTPS uses %q. Open default-app settings to repair both.", http, https)
	}
	state.IsDefault = state.Registered && httpsErr == nil && httpErr == nil && https == progID() && http == progID()
	return state
}

// MakeDefault opens Windows Settings on Gormlin's default-apps page. The user
// confirms there; nothing is changed silently. Read tells whether they did.
func MakeDefault(ctx context.Context) (string, error) {
	state := Read(ctx)
	if state.IsDefault {
		return OutcomeAlreadyDefault, nil
	}
	if !state.Registered {
		return "", errors.New("defaultbrowser: Gormlin is not registered as a browser yet")
	}
	uri := "ms-settings:defaultapps?registeredAppUser=" + identity()
	verb, target := windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(uri)
	if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return "", fmt.Errorf("defaultbrowser: open %s: %w", uri, err)
	}
	return OutcomeSettingsOpened, nil
}

var assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

// applicationName asks Windows for the name it shows people for a ProgId
// (ASSOCSTR_FRIENDLYAPPNAME), e.g. ChromeHTML -> "Google Chrome". 260 UTF-16
// units bounds the reply; a longer name is reported as an error, not cut.
func applicationName(progID string) (string, error) {
	const friendlyAppName = 4
	assoc, err := windows.UTF16PtrFromString(progID)
	if err != nil {
		return "", err
	}
	buffer := make([]uint16, 260)
	size := uint32(len(buffer))
	hr, _, _ := assocQueryString.Call(0, friendlyAppName, uintptr(unsafe.Pointer(assoc)), 0,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if hr != 0 {
		return "", fmt.Errorf("AssocQueryString HRESULT 0x%08X", uint32(hr))
	}
	return windows.UTF16ToString(buffer), nil
}

func setString(path, name, value string) (bool, error) {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	if existing, _, readErr := key.GetStringValue(name); readErr == nil && existing == value {
		return false, nil
	}
	return true, key.SetStringValue(name, value)
}

func getString(path, name string) (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	return value, err
}

// deleteTree removes a key and its subkeys; registry.DeleteKey is leaf-only.
func deleteTree(path string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	children, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return err
	}
	for _, child := range children {
		if err = deleteTree(path + `\` + child); err != nil {
			return err
		}
	}
	return registry.DeleteKey(registry.CURRENT_USER, path)
}
