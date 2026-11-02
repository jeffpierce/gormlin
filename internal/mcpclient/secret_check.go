package mcpclient

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/secretstore"
)

// unreadableSecret refuses to start a server whose Environment still holds a
// protected value: config load opens every readable one, so a value left in
// protected form is one that could not be decrypted. The cause names the
// variable and the store's error and becomes the server's status in Admin.
func unreadableSecret(cfg seam.MCPServerConfig) *connectionFailure {
	names := make([]string, 0, len(cfg.Environment))
	for name, value := range cfg.Environment {
		if secretstore.IsProtected(value) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	name := names[0]
	_, _, err := secretstore.Unprotect(cfg.Environment[name])
	detail := "it was unreadable when settings loaded; restart Gormlin or save the server again"
	if err != nil {
		detail = err.Error()
	}
	return &connectionFailure{cause: fmt.Sprintf("secret_unreadable: protected variable %s (%d unreadable) cannot be decrypted by %s: %s; re-enter it in Admin",
		name, len(names), secretstore.Method(), detail)}
}
