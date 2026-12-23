package tools

import "fmt"

// FSDirectoryRenamed is the correction for an fs list or search that still
// says directory, "" for every other call. Registry.run answers with it before
// any permission decision: the call has no path, so a decision would judge the
// workspace root instead of the folder the call names.
func FSDirectoryRenamed(family, action string, args map[string]any) string {
	if family != "fs" || action != "list" && action != "search" {
		return ""
	}
	if _, old := args["directory"]; !old {
		return ""
	}
	return fmt.Sprintf(`fs %s does not accept directory; use path instead, e.g. {"action":%q,"path":"sub","pattern":"example.txt"}`, action, action)
}
