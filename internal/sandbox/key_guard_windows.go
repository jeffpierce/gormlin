//go:build windows

package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Every app container on the machine may read HKCU\Environment, where people
// keep API keys. A Project child is an app container too, and Windows ignores
// a deny entry for an app-container SID. So the entries that let app
// containers in get a condition: the caller's token must hold markerGroup as
// an enabled group. Every signed-in user's token does; the one Project
// commands get (ProjectToken) holds it for deny only.
const (
	markerGroup     = "S-1-5-15" // NT AUTHORITY\This Organization
	markerCondition = ";(Member_of {SID(" + markerGroup + ")})"
	savedKeysFile   = "project-exec/registry-permissions.json"
)

// UserEnvironmentKeys are the HKEY_CURRENT_USER keys that hold the user's
// environment variables.
var UserEnvironmentKeys = []string{`Environment`, `Volatile Environment`}

var guardMu sync.Mutex

// guardKeys closes keys to Project commands. It writes a key only when an app
// container could still read it, after saving its permissions under dataRoot.
func guardKeys(keys []string, dataRoot string, log *slog.Logger) error {
	guardMu.Lock()
	defer guardMu.Unlock()
	for _, key := range keys {
		before, err := keySDDL(key)
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read the permissions of HKCU\\%s: %w", key, err)
		}
		after, inherited := guardSDDL(before)
		if after == before {
			continue
		}
		if inherited {
			return fmt.Errorf("app containers can read HKCU\\%s through a permission it inherits, which Gormlin does not change", key)
		}
		if err := saveKeySDDL(dataRoot, key, before); err != nil {
			return fmt.Errorf("save the permissions of HKCU\\%s before changing them: %w", key, err)
		}
		if err := setKeySDDL(key, after); err != nil {
			return fmt.Errorf("close HKCU\\%s to Project commands: %w", key, err)
		}
		now, err := keySDDL(key)
		if err != nil {
			return fmt.Errorf("read back the permissions of HKCU\\%s: %w", key, err)
		}
		log.Warn("registry key closed to Project commands", "module", "sandbox", "receipt", true, "key", `HKCU\`+key,
			"old_sddl", before, "new_sddl", now, "saved_in", filepath.Join(dataRoot, savedKeysFile),
			"effect", "app containers started by Gormlin can no longer read it; other programs are unaffected")
		if again, _ := guardSDDL(now); again != now {
			return fmt.Errorf("HKCU\\%s still lets app containers in after the change", key)
		}
	}
	return nil
}

// RestoreRegistryKey undoes guardKeys on one HKCU key.
func RestoreRegistryKey(key, dataRoot string) error {
	guardMu.Lock()
	defer guardMu.Unlock()
	now, err := keySDDL(key)
	if err != nil {
		return err
	}
	saved, err := savedKeySDDLs(dataRoot)
	if err != nil {
		return err
	}
	if entry, ok := saved[`HKCU\`+key]; ok {
		if guarded, _ := guardSDDL(entry.SDDL); guarded == now {
			return setKeySDDL(key, entry.SDDL)
		}
	}
	// Something else changed the key since: take only our condition away.
	return setKeySDDL(key, mapACEs(now, func(fields []string) []string {
		if fields[0] == "XA" && len(fields) == 7 && ";"+fields[6] == markerCondition {
			return append([]string{"A"}, fields[1:6]...)
		}
		return fields
	}))
}

// guardSDDL puts the condition on each allow entry for an app-package or
// capability SID and leaves every other entry as it is. inherited reports
// that one of them comes from the parent key.
func guardSDDL(sddl string) (out string, inherited bool) {
	out = mapACEs(sddl, func(fields []string) []string {
		if fields[0] != "A" || len(fields) != 6 || !(fields[5] == "AC" || strings.HasPrefix(fields[5], "S-1-15-")) {
			return fields
		}
		inherited = inherited || strings.Contains(fields[1], "ID")
		fields[0], fields[5] = "XA", fields[5]+markerCondition
		return fields
	})
	return out, inherited
}

// mapACEs rewrites the entries of a DACL string. A conditional entry holds
// nested parentheses, and its condition stays one field.
func mapACEs(sddl string, change func([]string) []string) string {
	var out strings.Builder
	depth, start := 0, 0
	for i, r := range sddl {
		switch {
		case r == '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case r == ')':
			if depth--; depth == 0 {
				out.WriteString("(" + strings.Join(change(strings.SplitN(sddl[start:i], ";", 7)), ";") + ")")
			}
		case depth == 0:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func keySDDL(key string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(`CURRENT_USER\`+key, windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	return sd.String(), nil
}

func setKeySDDL(key, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(`CURRENT_USER\`+key, windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

type savedKey struct {
	SDDL    string    `json:"sddl"`
	SavedAt time.Time `json:"saved_at"`
}

func savedKeySDDLs(dataRoot string) (map[string]savedKey, error) {
	saved := map[string]savedKey{}
	raw, err := os.ReadFile(filepath.Join(dataRoot, savedKeysFile))
	if errors.Is(err, os.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return nil, err
	}
	return saved, json.Unmarshal(raw, &saved)
}

// saveKeySDDL records what the key's permissions were before the change.
func saveKeySDDL(dataRoot, key, sddl string) error {
	saved, err := savedKeySDDLs(dataRoot)
	if err != nil {
		return err
	}
	saved[`HKCU\`+key] = savedKey{SDDL: sddl, SavedAt: time.Now()}
	return writeRecord(dataRoot, savedKeysFile, saved)
}

// writeRecord replaces one of Project mode's own files in the data folder.
func writeRecord(dataRoot, name string, value any) error {
	if !filepath.IsAbs(dataRoot) {
		return errors.New("no data folder is configured")
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dataRoot, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}
