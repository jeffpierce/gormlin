package sandbox

import (
	"path/filepath"
	"runtime"
	"strings"
)

// windowsKeep are the non-secret Windows variables git, go, node and pwsh need
// to find the system, program folders and the user's profile folders.
var windowsKeep = []string{
	"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "USERNAME", "USERDOMAIN", "COMPUTERNAME",
	"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "OS", "PUBLIC", "ALLUSERSPROFILE", "PROGRAMDATA",
	"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432",
	"PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER", "PROCESSOR_LEVEL", "PROCESSOR_REVISION", "NUMBER_OF_PROCESSORS",
}

// MinimalEnv is the environment of a sandboxed child: the few variables a
// process needs to run, the temp variables pointing at its private temp
// folder, GORMLIN_WORKSPACE, then extra (NAME=value) which wins. Nothing else
// of the host environment crosses.
func MinimalEnv(host []string, workspace, temp string, extra []string) []string {
	keep := map[string]bool{"PATH": true, "HOME": true, "LANG": true, "USER": true, "LOGNAME": true}
	if runtime.GOOS == "windows" {
		for _, n := range windowsKeep {
			keep[n] = true
		}
	}
	values := map[string]string{}
	order := []string{}
	set := func(name, value string) {
		key := name
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(name)
		}
		if _, ok := values[key]; !ok {
			order = append(order, key)
		}
		values[key] = value
	}
	for _, entry := range host {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name != "" && keep[strings.ToUpper(name)] {
			set(name, value)
		}
	}
	for _, name := range []string{"TEMP", "TMP", "TMPDIR", "GOTMPDIR"} {
		set(name, temp)
	}
	set("GORMLIN_WORKSPACE", workspace)
	for _, entry := range extra {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			set(name, value)
		}
	}
	out := make([]string, 0, len(order))
	for _, name := range order {
		out = append(out, name+"="+values[name])
	}
	return out
}

// cacheEnv points the tool caches at cache, the one shared folder a
// write-limited child may write besides its workspace and temp. Empty cache
// (the full tier) leaves the tools on their own caches.
func cacheEnv(cache string) []string {
	if cache == "" {
		return nil
	}
	return []string{
		"GOCACHE=" + filepath.Join(cache, "go-build"),
		"GOMODCACHE=" + filepath.Join(cache, "go-mod"),
		// Go keeps its record of the checksum database here, not in the module
		// cache, and downloads no new module or toolchain without it.
		"GOPATH=" + filepath.Join(cache, "go"),
		"npm_config_cache=" + filepath.Join(cache, "npm"),
		"PIP_CACHE_DIR=" + filepath.Join(cache, "pip"),
	}
}
