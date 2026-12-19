package mcpconfig

import (
	"fmt"
	"sort"
	"strings"
)

// DefaultAgent is the built-in target coding agent used when none is specified.
const DefaultAgent = "antigravity"

// Format identifies how MCP server entries are structured and serialized for a
// target coding agent configuration file.
type Format string

const (
	// FormatMCPServersJSON uses top-level "mcpServers" with {command, args, env}.
	FormatMCPServersJSON Format = "mcp_servers_json"
	// FormatVSCodeJSON uses top-level "servers" with {type: "stdio", command, args, env}.
	FormatVSCodeJSON Format = "vscode_json"
	// FormatOpenCodeJSON uses top-level "mcp" with {type: "local", command: [...], environment: {...}, enabled: true}.
	FormatOpenCodeJSON Format = "opencode_json"
	// FormatZedJSON uses top-level "context_servers" with {command, args, env}.
	FormatZedJSON Format = "zed_json"
	// FormatCodexTOML uses TOML [mcp_servers.<name>] and [mcp_servers.<name>.env] sections.
	FormatCodexTOML Format = "codex_toml"
)

// RootKey returns the top-level JSON key for JSON-based formats, or "" for TOML.
func (f Format) RootKey() string {
	switch f {
	case FormatMCPServersJSON:
		return "mcpServers"
	case FormatVSCodeJSON:
		return "servers"
	case FormatOpenCodeJSON:
		return "mcp"
	case FormatZedJSON:
		return "context_servers"
	default:
		return ""
	}
}

// IsValid reports whether f is a recognized MCP config format.
func (f Format) IsValid() bool {
	switch f {
	case FormatMCPServersJSON, FormatVSCodeJSON, FormatOpenCodeJSON, FormatZedJSON, FormatCodexTOML:
		return true
	default:
		return false
	}
}

// NormalizeFormat maps canonical format names and user-friendly aliases to a
// supported Format constant.
func NormalizeFormat(s string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "mcp_servers_json", "mcpservers", "mcp_servers", "mcp-servers", "mcpservers_json", "mcpservers-json":
		return FormatMCPServersJSON, nil
	case "vscode_json", "vscode", "vs-code", "vs_code", "servers", "copilot", "github-copilot":
		return FormatVSCodeJSON, nil
	case "opencode_json", "opencode", "open-code", "open_code", "mcp":
		return FormatOpenCodeJSON, nil
	case "zed_json", "zed", "context_servers", "context-servers", "contextservers":
		return FormatZedJSON, nil
	case "codex_toml", "codex", "toml", "mcp_servers_toml":
		return FormatCodexTOML, nil
	default:
		return "", fmt.Errorf("mcpconfig: unknown format %q", s)
	}
}

// AgentSpec describes a coding agent's default MCP configuration location and format.
type AgentSpec struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	DefaultPath string   `json:"default_path"`
	Aliases     []string `json:"aliases,omitempty"`
	Format      Format   `json:"format"`
	Notes       string   `json:"notes,omitempty"`
}

func (a AgentSpec) clone() AgentSpec {
	out := a
	if len(a.Aliases) > 0 {
		out.Aliases = append([]string(nil), a.Aliases...)
	}
	return out
}

var builtinAgents = []AgentSpec{
	{
		Name:        "antigravity",
		DisplayName: "Antigravity",
		DefaultPath: ".agents/mcp_config.json",
		Format:      FormatMCPServersJSON,
		Notes:       "Default ArtCraft MCP target (.agents/mcp_config.json).",
	},
	{
		Name:        "claude",
		DisplayName: "Claude Code",
		DefaultPath: ".mcp.json",
		Aliases:     []string{"claude-code"},
		Format:      FormatMCPServersJSON,
		Notes:       "Project-scoped Claude Code MCP configuration.",
	},
	{
		Name:        "codex",
		DisplayName: "Codex",
		DefaultPath: ".codex/config.toml",
		Aliases:     []string{"openai-codex", "codex-cli"},
		Format:      FormatCodexTOML,
		Notes:       "Codex TOML config preserving comments and unrelated settings.",
	},
	{
		Name:        "cursor",
		DisplayName: "Cursor",
		DefaultPath: ".cursor/mcp.json",
		Format:      FormatMCPServersJSON,
		Notes:       "Project-scoped Cursor MCP configuration.",
	},
	{
		Name:        "gemini",
		DisplayName: "Gemini CLI",
		DefaultPath: ".gemini/settings.json",
		Aliases:     []string{"gemini-cli"},
		Format:      FormatMCPServersJSON,
		Notes:       "Gemini CLI settings file preserving non-MCP keys.",
	},
	{
		Name:        "opencode",
		DisplayName: "OpenCode",
		DefaultPath: "opencode.json",
		Format:      FormatOpenCodeJSON,
		Notes:       "OpenCode config using top-level \"mcp\" with local command array.",
	},
	{
		Name:        "roo",
		DisplayName: "Roo Code",
		DefaultPath: ".roo/mcp.json",
		Aliases:     []string{"roocode", "roo-code"},
		Format:      FormatMCPServersJSON,
		Notes:       "Project-scoped Roo Code MCP configuration.",
	},
	{
		Name:        "vscode",
		DisplayName: "VS Code",
		DefaultPath: ".vscode/mcp.json",
		Aliases:     []string{"copilot", "github-copilot", "vs-code"},
		Format:      FormatVSCodeJSON,
		Notes:       "VS Code / GitHub Copilot MCP config using \"servers\" and type \"stdio\".",
	},
	{
		Name:        "windsurf",
		DisplayName: "Windsurf",
		DefaultPath: "~/.codeium/windsurf/mcp_config.json",
		Format:      FormatMCPServersJSON,
		Notes:       "User-global Windsurf MCP configuration.",
	},
	{
		Name:        "zed",
		DisplayName: "Zed",
		DefaultPath: ".zed/settings.json",
		Format:      FormatZedJSON,
		Notes:       "Zed project settings using \"context_servers\".",
	},
}

var agentIndex = buildAgentIndex(builtinAgents)

func buildAgentIndex(specs []AgentSpec) map[string]AgentSpec {
	idx := make(map[string]AgentSpec, len(specs)*2)
	for _, spec := range specs {
		idx[strings.ToLower(spec.Name)] = spec
		for _, alias := range spec.Aliases {
			idx[strings.ToLower(alias)] = spec
		}
	}
	return idx
}

// LookupAgent resolves a built-in coding agent by canonical name or alias.
func LookupAgent(name string) (AgentSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return AgentSpec{}, false
	}
	spec, ok := agentIndex[key]
	if !ok {
		return AgentSpec{}, false
	}
	return spec.clone(), true
}

// ListAgents returns all built-in coding agent specs sorted deterministically by Name.
func ListAgents() []AgentSpec {
	out := make([]AgentSpec, len(builtinAgents))
	for i, spec := range builtinAgents {
		out[i] = spec.clone()
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}
