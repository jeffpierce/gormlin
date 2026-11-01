package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func makeTransport(ctx context.Context, cfg seam.MCPServerConfig, observer *rawObserver, operationID seam.OpaqueID, generation, revision uint64, log *slog.Logger) (mcp.Transport, string, *procspawn.Cmd, func(), error) {
	switch cfg.Transport {
	case "stdio":
		if log == nil {
			log = slog.Default()
		}
		childEnv, withheld, explicitTargets, explicitSources := resolvedEnvironment(cfg.Environment, cfg.EnvironmentFrom)
		var resolved string
		var command *procspawn.Cmd
		var stopContainer func()
		if launch, ok, err := containerLaunch(ctx, cfg, childEnv); err != nil {
			return nil, "", nil, nil, err
		} else if ok {
			resolved = launch.Spec.Executable
			command = procspawn.Command(resolved, launch.Spec.Args...)
			stopContainer = func() {
				if err := launch.Kill(context.Background()); err != nil {
					log.Warn("mcp client container kill failed", "module", "mcp.client", "server", cfg.Name, "cause", err.Error())
				}
			}
			defer launch.Release()
		} else {
			path, err := exec.LookPath(cfg.Command)
			if err != nil {
				return nil, "", nil, nil, errors.New("executable_not_found")
			}
			resolved = path
			command = procspawn.Command(resolved, cfg.Arguments...)
		}
		command.Stderr = &stderrTail{}
		command.Dir = cfg.WorkingDirectory
		log.InfoContext(ctx, "mcp client stdio child environment credentials withheld",
			"module", "mcp.client", "operation_id", operationID, "server", cfg.Name,
			"generation", generation, "config_revision", revision,
			"decision", "withhold_inherited_credentials",
			"cause", "provider credential variables are removed unless explicitly configured for this server",
			"withheld_names", withheld, "explicit_environment_names", explicitTargets,
			"explicit_source_names", explicitSources, "receipt", true)
		command.Env = childEnv
		hideConsole(command)
		return &observedTransport{inner: &commandTransport{command: command, stopContainer: stopContainer}, observer: observer}, resolved, command, nil, nil
	case "streamable-http", "sse":
		parsed, err := url.Parse(cfg.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, "", nil, nil, errors.New("invalid_endpoint")
		}
		base, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, "", nil, nil, errors.New("http_transport_unavailable")
		}
		transport := base.Clone()
		client := &http.Client{Transport: &observedRoundTripper{base: transport, observer: observer, config: cloneConfig(cfg)}}
		closeFn := func() { transport.CloseIdleConnections() }
		if cfg.Transport == "sse" {
			return &mcp.SSEClientTransport{Endpoint: cfg.URL, HTTPClient: client, MaxEventSize: maxObservedFrame}, "", nil, closeFn, nil
		}
		return &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: client, MaxEventSize: maxObservedFrame}, "", nil, closeFn, nil
	default:
		return nil, "", nil, nil, errors.New("unsupported_transport")
	}
}

func resolvedEnvironment(literals, sources map[string]string) ([]string, []string, []string, []string) {
	values := map[string]string{}
	withheldFromHost := map[string]struct{}{}
	for _, entry := range os.Environ() {
		if at := strings.IndexByte(entry, '='); at > 0 {
			name, value := entry[:at], entry[at+1:]
			if credentialEnvironmentName(name) {
				withheldFromHost[name] = struct{}{}
				continue
			}
			values[name] = value
		}
	}
	for name, value := range literals {
		values[name] = value
	}
	for name, source := range sources {
		if value, ok := os.LookupEnv(source); ok {
			values[name] = value
		} else {
			delete(values, name)
		}
	}
	withheld := make([]string, 0, len(withheldFromHost))
	for name := range withheldFromHost {
		if !hasEnvironmentName(values, name) {
			withheld = append(withheld, name)
		}
	}

	explicitTargets := make([]string, 0, len(literals)+len(sources))
	for name := range literals {
		explicitTargets = append(explicitTargets, name)
	}
	for name := range sources {
		explicitTargets = append(explicitTargets, name)
	}
	explicitTargets = uniqueSorted(explicitTargets)
	explicitSources := make([]string, 0, len(sources))
	for _, name := range sources {
		explicitSources = append(explicitSources, name)
	}
	explicitSources = uniqueSorted(explicitSources)
	sort.Strings(withheld)
	out := make([]string, 0, len(values))
	for name, value := range values {
		out = append(out, name+"="+value)
	}
	sortStrings(out)
	return out, withheld, explicitTargets, explicitSources
}

func credentialEnvironmentName(name string) bool {
	candidate := strings.ToUpper(name)
	switch candidate {
	case "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OLLAMA_API_KEY":
		return true
	}
	for _, names := range seam.CredentialDiscoveryEnvNames {
		for _, known := range names {
			if strings.EqualFold(name, known) {
				return true
			}
		}
	}
	return false
}

func hasEnvironmentName(values map[string]string, name string) bool {
	for candidate := range values {
		if strings.EqualFold(candidate, name) {
			return true
		}
	}
	return false
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

func newOperationID(ctx context.Context) seam.OpaqueID {
	operationID := seam.OpaqueID("")
	if ctx != nil {
		operationID = seam.OpaqueID(tools.ExecutionContextFrom(ctx).OperationID)
	}
	if operationID == "" {
		operationID = seam.OpaqueID(uuid.NewString())
	}
	return operationID
}

func resolveHeaders(cfg seam.MCPServerConfig) http.Header {
	header := make(http.Header)
	for name, source := range cfg.HeaderEnvironment {
		if value, ok := os.LookupEnv(source); ok && value != "" {
			header.Set(name, value)
		}
	}
	if cfg.BearerTokenEnvironment != "" {
		if value, ok := os.LookupEnv(cfg.BearerTokenEnvironment); ok && value != "" {
			header.Set("Authorization", "Bearer "+value)
		}
	}
	return header
}

func validateConfigList(configs []seam.MCPServerConfig) error {
	seen := map[string]bool{}
	for _, cfg := range configs {
		if err := validateConfig(cfg); err != nil {
			return err
		}
		if seen[cfg.Name] {
			return fmt.Errorf("duplicate MCP server name %q", cfg.Name)
		}
		seen[cfg.Name] = true
	}
	return nil
}

func validateConfig(cfg seam.MCPServerConfig) error {
	if strings.TrimSpace(cfg.Name) == "" {
		return errors.New("MCP server name is required")
	}
	switch cfg.Transport {
	case "stdio":
		if strings.TrimSpace(cfg.Command) == "" {
			return errors.New("stdio MCP server command is required")
		}
	case "streamable-http", "sse":
		parsed, err := url.Parse(cfg.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return errors.New("MCP server URL must use HTTP or HTTPS")
		}
	default:
		return errors.New("MCP server transport must be stdio, streamable-http, or sse")
	}
	for name := range cfg.HeaderEnvironment {
		if strings.TrimSpace(name) == "" || http.CanonicalHeaderKey(name) == "" {
			return errors.New("MCP header name is invalid")
		}
	}
	for name := range cfg.Environment {
		if strings.TrimSpace(name) == "" {
			return errors.New("MCP environment variable name is invalid")
		}
	}
	for name, source := range cfg.EnvironmentFrom {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(source) == "" {
			return errors.New("MCP environment source is invalid")
		}
	}
	return nil
}

func sortStrings(values []string) { sort.Strings(values) }
