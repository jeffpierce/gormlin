package codexinstall

import (
	"os"
	"runtime"
	"sort"
	"strings"
)

func currentEnvironment() map[string]string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name != "" {
			values[name] = value
		}
	}
	return values
}

func renderEnvironment(values map[string]string, allowed []string, explicit ...string) []string {
	keys := make(map[string]string, len(allowed)+len(explicit))
	for _, name := range allowed {
		keys[environmentKey(name)] = name
	}
	for _, name := range explicit {
		keys[environmentKey(name)] = name
	}
	selected := make(map[string]string, len(keys))
	for name, value := range values {
		if canonical, ok := keys[environmentKey(name)]; ok {
			selected[canonical] = value
		}
	}
	for _, name := range explicit {
		if _, ok := selected[name]; !ok {
			if strings.EqualFold(name, "CODEX_NON_INTERACTIVE") {
				selected[name] = "1"
			}
		}
	}
	out := make([]string, 0, len(selected))
	for name, value := range selected {
		out = append(out, name+"="+value)
	}
	sort.Strings(out)
	return out
}

func environmentKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}
