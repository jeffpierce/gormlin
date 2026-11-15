package config

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/secretstore"
)

type sealedEnv struct {
	plainHash [sha256.Size]byte
	wire      string
}

var sealedMu sync.Mutex
var sealedCache = map[string]map[string]sealedEnv{}

// stageConfigSecrets creates immutable material without changing any published
// reference. Its settlement is mandatory, exactly once, after the settings write.
// Cache identity includes the opened data root, not just an MCP server's name.
func stageConfigSecrets(stored *Config) func(bool) {
	sealedMu.Lock()
	root, err := filepath.Abs(stored.DataRoot)
	if err != nil {
		root = stored.DataRoot
	}
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(root))))
	prior := sealedCache[scope]
	next := map[string]sealedEnv{}
	created := []string{}
	seal := func(id, subject, value string) string {
		if value == "" || secretstore.IsProtected(value) {
			return value
		}
		hash := sha256.Sum256([]byte(value))
		if cached, ok := prior[id]; ok && cached.plainHash == hash {
			next[id] = cached
			return cached.wire
		}
		wire, err := secretstore.ProtectVersion("profile/"+scope+"/"+id, []byte(value))
		if err != nil {
			secretstore.NoteUnprotected(subject, err)
			return value
		}
		secretstore.ClearNotice(subject)
		created = append(created, wire)
		next[id] = sealedEnv{plainHash: hash, wire: wire}
		return wire
	}
	for _, server := range stored.MCPServers {
		for name, value := range server.Environment {
			// Length-delimited coordinates prevent separator collisions.
			id := fmt.Sprintf("mcp/%d:%s/%d:%s", len(server.Name), server.Name, len(name), name)
			server.Environment[name] = seal(id, mcpEnvSubject(server.Name, name), value)
		}
	}
	stored.WebSearchBraveKey = seal(webSearchKeyID, webSearchKeySubject, stored.WebSearchBraveKey)
	return func(committed bool) {
		defer sealedMu.Unlock()
		if committed {
			sealedCache[scope] = next
			// Retain formerly published material: copied profiles and backups can still
			// reference it. Only unpublished versions are safe to automatically remove.
			return
		}
		for _, wire := range created {
			if err := secretstore.Delete(wire); err != nil {
				slog.Default().Warn("unpublished configuration secret cleanup failed", "module", "config", "profile", scope, "cause", err.Error(), "effect", "unused protected material retained; published secrets unchanged")
			}
		}
	}
}
