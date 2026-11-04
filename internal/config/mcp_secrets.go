package config

import (
	"crypto/sha256"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/secretstore"
)

// MCP server environment values are secrets (tokens, keys). In memory they are
// plaintext; on disk (settings.json) each is the secretstore protected form.
// sealMCPEnvironment runs at persist, openMCPEnvironment at load.

type sealedEnv struct {
	plainHash [sha256.Size]byte
	wire      string
}

var (
	sealedMu    sync.Mutex
	sealedCache = map[string]sealedEnv{} // keychain/DPAPI id -> last sealed form
)

func mcpEnvID(server, name string) string { return "mcp/" + server + "/" + name }

func mcpEnvSubject(server, name string) string { return "MCP server " + server + " variable " + name }

// sealMCPEnvironment returns servers with every Environment value protected.
// A value the store cannot protect stays plaintext and raises the Admin
// notice; saving never fails for it. servers is mutated in place (callers pass
// the storage clone).
func sealMCPEnvironment(servers []seam.MCPServerConfig) {
	sealedMu.Lock()
	defer sealedMu.Unlock()
	live := map[string]bool{}
	for _, server := range servers {
		for name, value := range server.Environment {
			if value == "" {
				continue
			}
			id := mcpEnvID(server.Name, name)
			live[id] = true
			if secretstore.IsProtected(value) {
				continue // unreadable at load; written back untouched
			}
			hash := sha256.Sum256([]byte(value))
			if cached, ok := sealedCache[id]; ok && cached.plainHash == hash {
				server.Environment[name] = cached.wire
				continue
			}
			wire, err := secretstore.Protect(id, []byte(value))
			if err != nil {
				secretstore.NoteUnprotected(mcpEnvSubject(server.Name, name), err)
				continue
			}
			secretstore.ClearNotice(mcpEnvSubject(server.Name, name))
			sealedCache[id] = sealedEnv{plainHash: hash, wire: wire}
			server.Environment[name] = wire
		}
	}
	for id, cached := range sealedCache {
		if live[id] {
			continue
		}
		if err := secretstore.Delete(cached.wire); err != nil {
			slog.Default().Warn("mcp environment keychain item not removed", "module", "config", "id", id, "cause", err.Error())
		}
		delete(sealedCache, id)
	}
}

// openMCPEnvironment replaces protected Environment values with their
// plaintext, in place. upgrade reports that at least one stored value was
// plaintext, so the caller persists once to protect it (receipt logged here).
// A protected value that cannot be opened stays in protected form and is
// logged with its cause; the MCP manager then refuses to start that server rather
// than running with a wrong secret.
func openMCPEnvironment(servers []seam.MCPServerConfig) (upgrade bool) {
	sealedMu.Lock()
	defer sealedMu.Unlock()
	for _, server := range servers {
		for name, value := range server.Environment {
			plain, protected, err := secretstore.Unprotect(value)
			if err != nil {
				// Kept in protected form: the MCP manager refuses to start the server
				// and Admin shows the cause, and the stored value is not lost.
				slog.Default().Error("mcp environment secret could not be opened; the server will not start", "effect", "this MCP server will not start; its stored value is kept", "effect", "this MCP server will not start; its stored value is kept", "module", "config", "server", server.Name,
					"variable", name, "store", secretstore.Method(), "receipt", true, "cause", err.Error())
				continue
			}
			if !protected {
				if value != "" {
					upgrade = true
				}
				continue
			}
			id := mcpEnvID(server.Name, name)
			sealedCache[id] = sealedEnv{plainHash: sha256.Sum256(plain), wire: value}
			server.Environment[name] = string(plain)
		}
	}
	if upgrade {
		slog.Default().Info("mcp environment secrets will be protected", "module", "config", "receipt", true,
			"store", secretstore.Method(), "servers", len(servers))
	}
	return upgrade
}
