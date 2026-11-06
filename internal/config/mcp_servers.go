package config

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const mcpServerLimit = 64

var (
	mcpEnvName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	mcpHeaderName = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
)

func cloneMCPServers(servers []seam.MCPServerConfig) []seam.MCPServerConfig {
	if servers == nil {
		return nil
	}
	out := make([]seam.MCPServerConfig, len(servers))
	for i, server := range servers {
		out[i] = server
		out[i].Arguments = cloneStrings(server.Arguments)
		out[i].HiddenTools = cloneStrings(server.HiddenTools)
		out[i].Environment = cloneStringMap(server.Environment)
		out[i].EnvironmentFrom = cloneStringMap(server.EnvironmentFrom)
		out[i].HeaderEnvironment = cloneStringMap(server.HeaderEnvironment)
		out[i].Sandbox = cloneMCPSandbox(server.Sandbox)
	}
	return out
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func cloneMCPServerPatches(patches []seam.MCPServerPatch) []seam.MCPServerPatch {
	if patches == nil {
		return nil
	}
	out := make([]seam.MCPServerPatch, len(patches))
	for i, patch := range patches {
		out[i] = patch
		out[i].MCPServerConfig = cloneMCPServers([]seam.MCPServerConfig{patch.MCPServerConfig})[0]
	}
	return out
}

func projectMCPServerViews(servers []seam.MCPServerConfig) []seam.MCPServerView {
	views := make([]seam.MCPServerView, 0, len(servers))
	for _, server := range servers {
		keys := make([]string, 0, len(server.Environment))
		for key := range server.Environment {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		server.Environment = nil
		redactedURL, redacted := redactMCPServerURL(server.URL)
		server.URL = redactedURL
		views = append(views, seam.MCPServerView{MCPServerConfig: server, EnvironmentKeys: keys, URLRedacted: redacted})
	}
	return views
}

func redactMCPServerURL(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		if raw == "" {
			return raw, false
		}
		return "URL hidden because its sensitive components could not be parsed", true
	}
	redacted := false
	if parsed.User != nil {
		parsed.User = nil
		redacted = true
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		parsed.RawQuery = ""
		parsed.ForceQuery = false
		redacted = true
	}
	if parsed.Fragment != "" || parsed.RawFragment != "" {
		parsed.Fragment = ""
		parsed.RawFragment = ""
		redacted = true
	}
	return parsed.String(), redacted
}

// applyMCPServersPatch swaps the ordered list and carries literal environment
// values forward only for the exact same server name when Environment is omitted.
func applyMCPServersPatch(current []seam.MCPServerConfig, requested []seam.MCPServerPatch) ([]seam.MCPServerConfig, error) {
	byName := make(map[string]seam.MCPServerConfig, len(current))
	for _, server := range current {
		byName[server.Name] = server
	}
	configs := make([]seam.MCPServerConfig, len(requested))
	for i, patch := range requested {
		configs[i] = patch.MCPServerConfig
		if err := validateMCPSandbox(configs[i]); err != nil {
			return nil, invalidPolicy(err.Error())
		}
		if patch.PreserveURL {
			previous, ok := byName[patch.Name]
			if !ok {
				return nil, invalidPolicy(fmt.Sprintf("MCP server %q cannot preserve a URL because no exact saved server name exists", patch.Name))
			}
			configs[i].URL = previous.URL
		}
	}
	return applyMCPServerConfigs(current, configs)
}

func applyMCPServerConfigs(current, requested []seam.MCPServerConfig) ([]seam.MCPServerConfig, error) {
	if len(requested) > mcpServerLimit {
		return nil, invalidPolicy(fmt.Sprintf("mcp_servers contains %d servers; at most %d are allowed", len(requested), mcpServerLimit))
	}
	byName := make(map[string]seam.MCPServerConfig, len(current))
	for _, server := range current {
		byName[server.Name] = server
	}
	out := cloneMCPServers(requested)
	for i := range out {
		if out[i].Environment == nil {
			if previous, ok := byName[out[i].Name]; ok {
				out[i].Environment = cloneStringMap(previous.Environment)
			}
		}
	}
	if err := validateMCPServers(out); err != nil {
		return nil, invalidPolicy(err.Error())
	}
	return out, nil
}

func validateMCPServers(servers []seam.MCPServerConfig) error {
	if len(servers) > mcpServerLimit {
		return fmt.Errorf("mcp_servers contains more than %d servers", mcpServerLimit)
	}
	seen := make(map[string]struct{}, len(servers))
	for _, server := range servers {
		if strings.TrimSpace(server.Name) == "" || strings.TrimSpace(server.Name) != server.Name || len(server.Name) > 128 || strings.ContainsAny(server.Name, "\r\n\x00") {
			return fmt.Errorf("MCP server name must be a nonblank, unpadded name of at most 128 characters")
		}
		if _, ok := seen[server.Name]; ok {
			return fmt.Errorf("MCP server name %q is listed twice", server.Name)
		}
		seen[server.Name] = struct{}{}
		if len(server.Arguments) > 128 {
			return fmt.Errorf("MCP server %q has more than 128 argv entries", server.Name)
		}
		if len(server.HiddenTools) > 128 {
			return fmt.Errorf("MCP server %q hides more than 128 tools", server.Name)
		}
		for _, hidden := range server.HiddenTools {
			if strings.TrimSpace(hidden) == "" || len(hidden) > 128 {
				return fmt.Errorf("MCP server %q has a blank or overlong hidden tool name", server.Name)
			}
		}
		if err := validateMCPEnvironment(server); err != nil {
			return err
		}
		switch server.Transport {
		case "stdio":
			if strings.TrimSpace(server.Command) == "" || strings.TrimSpace(server.Command) != server.Command || server.URL != "" || len(server.HeaderEnvironment) != 0 || server.BearerTokenEnvironment != "" {
				return fmt.Errorf("MCP server %q with stdio needs a command and cannot set an HTTP URL or header sources", server.Name)
			}
		case "streamable-http", "sse":
			parsed, err := url.ParseRequestURI(server.URL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
				return fmt.Errorf("MCP server %q needs an absolute HTTP or HTTPS URL", server.Name)
			}
			if server.Command != "" || len(server.Arguments) != 0 || server.WorkingDirectory != "" || len(server.Environment) != 0 || len(server.EnvironmentFrom) != 0 {
				return fmt.Errorf("MCP server %q with HTTP transport cannot set stdio command, argv, working directory, or process environment", server.Name)
			}
		default:
			return fmt.Errorf("MCP server %q has unsupported transport %q; use stdio, streamable-http, or sse", server.Name, server.Transport)
		}
	}
	return nil
}

func validateMCPEnvironment(server seam.MCPServerConfig) error {
	if len(server.Environment) > 128 || len(server.EnvironmentFrom) > 128 || len(server.HeaderEnvironment) > 128 {
		return fmt.Errorf("MCP server %q has more than 128 environment or header entries", server.Name)
	}
	for target, value := range server.Environment {
		if !mcpEnvName.MatchString(target) {
			return fmt.Errorf("MCP server %q has invalid environment name %q", server.Name, target)
		}
		if len(value) > 32768 {
			return fmt.Errorf("MCP server %q environment value for %q is too long", server.Name, target)
		}
	}
	for target, source := range server.EnvironmentFrom {
		if !mcpEnvName.MatchString(target) || !mcpEnvName.MatchString(source) {
			return fmt.Errorf("MCP server %q environment sources need valid target and host variable names", server.Name)
		}
	}
	for header, source := range server.HeaderEnvironment {
		if !mcpHeaderName.MatchString(header) || !mcpEnvName.MatchString(source) {
			return fmt.Errorf("MCP server %q header sources need valid header and host variable names", server.Name)
		}
	}
	if server.BearerTokenEnvironment != "" && !mcpEnvName.MatchString(server.BearerTokenEnvironment) {
		return fmt.Errorf("MCP server %q bearer token source must be a host environment variable name", server.Name)
	}
	return nil
}
