package mcpgateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// serverConfigInput is one row of the Admin MCP servers form. Like the form,
// it takes no literal environment values: process environment and HTTP
// headers name host variables, and literal values already saved for the
// server are kept by the config authority (Environment omitted).
type serverConfigInput struct {
	Transport              *seam.MCPTransport `json:"transport,omitempty"`
	Enabled                *bool              `json:"enabled,omitempty"`
	Command                *string            `json:"command,omitempty"`
	Arguments              *[]string          `json:"arguments,omitempty"`
	WorkingDirectory       *string            `json:"working_directory,omitempty"`
	EnvironmentFrom        *map[string]string `json:"environment_from,omitempty"`
	Sandbox                *seam.MCPSandbox   `json:"sandbox,omitempty"`
	URL                    *string            `json:"url,omitempty"`
	HeaderEnvironment      *map[string]string `json:"header_environment,omitempty"`
	BearerTokenEnvironment *string            `json:"bearer_token_environment,omitempty"`
	Shared                 *bool              `json:"shared,omitempty"`
}

func decodeServerConfig(raw json.RawMessage) (serverConfigInput, bool, error) {
	var in serverConfigInput
	if len(bytes.TrimSpace(raw)) == 0 {
		return in, false, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, false, fmt.Errorf("invalid server_config: %w", err)
	}
	return in, in != (serverConfigInput{}), nil
}

// serverItem turns one tool action into the per-item MCP patch Admin sends
// for one row (seam.MCPServerItemPatch). Only that server is sent: the host
// applies it to the live list, so servers saved meanwhile are untouched.
// update merges the given fields over the saved server as read now; a
// redacted URL is preserved and omitted literal environment is kept by the
// config authority.
func serverItem(views []seam.MCPServerView, action, name string, in serverConfigInput, hasInput bool) (seam.MCPServerItemPatch, error) {
	switch action {
	case "add":
		if in.Transport == nil {
			return seam.MCPServerItemPatch{}, errors.New("add needs server_config.transport (stdio, streamable-http or sse)")
		}
		patch := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: name, Transport: *in.Transport}}
		mergeServerConfig(&patch, in)
		return seam.MCPServerItemPatch{Op: seam.ConfigItemAdd, Name: name, Server: &patch}, nil
	case "update":
		if !hasInput {
			return seam.MCPServerItemPatch{}, errors.New("update needs server_config with at least one field to change")
		}
		for _, view := range views {
			if view.Name == name {
				patch := seam.MCPServerPatch{MCPServerConfig: view.MCPServerConfig, PreserveURL: view.URLRedacted}
				mergeServerConfig(&patch, in)
				return seam.MCPServerItemPatch{Op: seam.ConfigItemEdit, Name: name, Server: &patch}, nil
			}
		}
		return seam.MCPServerItemPatch{}, unknownConfiguredServer(name)
	case "remove":
		return seam.MCPServerItemPatch{Op: seam.ConfigItemRemove, Name: name}, nil
	}
	return seam.MCPServerItemPatch{}, fmt.Errorf("unsupported MCP configuration action %q", action)
}

// mergeServerConfig writes the given fields over one row. A transport change
// clears the other transport's fields, which the validator would refuse.
func mergeServerConfig(patch *seam.MCPServerPatch, in serverConfigInput) {
	c := &patch.MCPServerConfig
	if in.Transport != nil && *in.Transport != c.Transport {
		c.Transport = *in.Transport
		if c.Transport == seam.MCPTransportStdio {
			c.URL, c.HeaderEnvironment, c.BearerTokenEnvironment, patch.PreserveURL = "", nil, "", false
		} else {
			c.Command, c.Arguments, c.WorkingDirectory, c.EnvironmentFrom, c.Sandbox = "", nil, "", nil, nil
			c.Environment = map[string]string{} // explicit empty clears saved literal values
		}
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Command != nil {
		c.Command = *in.Command
	}
	if in.Arguments != nil {
		c.Arguments = append([]string{}, (*in.Arguments)...)
	}
	if in.WorkingDirectory != nil {
		c.WorkingDirectory = *in.WorkingDirectory
	}
	if in.EnvironmentFrom != nil {
		c.EnvironmentFrom = copyMap(*in.EnvironmentFrom)
	}
	if in.Sandbox != nil {
		sandbox := *in.Sandbox
		c.Sandbox = &sandbox
	}
	if in.URL != nil {
		c.URL, patch.PreserveURL = *in.URL, false
	}
	if in.HeaderEnvironment != nil {
		c.HeaderEnvironment = copyMap(*in.HeaderEnvironment)
	}
	if in.BearerTokenEnvironment != nil {
		c.BearerTokenEnvironment = *in.BearerTokenEnvironment
	}
	if in.Shared != nil {
		shared := *in.Shared
		c.Shared = &shared
	}
}

func copyMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func unknownConfiguredServer(name string) error {
	return fmt.Errorf("no saved MCP server is named %q; mcp status lists the saved servers", name)
}
