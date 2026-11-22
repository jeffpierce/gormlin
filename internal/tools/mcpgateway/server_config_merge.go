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

// editServerList turns the saved list, as Admin reads it, into the whole-list
// patch Admin would send after adding, editing or removing one row. Every
// other row is sent back unchanged: redacted URLs are preserved, and omitted
// literal environment is kept by the config authority.
func editServerList(views []seam.MCPServerView, action, name string, in serverConfigInput, hasInput bool) ([]seam.MCPServerPatch, error) {
	index := -1
	patches := make([]seam.MCPServerPatch, 0, len(views)+1)
	for i, view := range views {
		if view.Name == name {
			index = i
		}
		patches = append(patches, seam.MCPServerPatch{MCPServerConfig: view.MCPServerConfig, PreserveURL: view.URLRedacted})
	}
	switch action {
	case "add":
		if index >= 0 {
			return nil, fmt.Errorf("MCP server %q already exists; use update to change it", name)
		}
		if in.Transport == nil {
			return nil, errors.New("add needs server_config.transport (stdio, streamable-http or sse)")
		}
		patch := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: name, Transport: *in.Transport}}
		mergeServerConfig(&patch, in)
		return append(patches, patch), nil
	case "update":
		if index < 0 {
			return nil, unknownConfiguredServer(name)
		}
		if !hasInput {
			return nil, errors.New("update needs server_config with at least one field to change")
		}
		mergeServerConfig(&patches[index], in)
		return patches, nil
	case "remove":
		if index < 0 {
			return nil, unknownConfiguredServer(name)
		}
		return append(patches[:index], patches[index+1:]...), nil
	}
	return nil, fmt.Errorf("unsupported MCP configuration action %q", action)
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
