package mcpconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergeAndWriteFreshFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".agents", "mcp_config.json")

	managed := map[string]ServerConfig{
		"solidcraft": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7001"},
		},
	}

	if err := MergeAndWrite(path, managed, nil); err != nil {
		t.Fatalf("MergeAndWrite failed: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	content := string(raw)
	if !strings.HasSuffix(content, "\n") {
		t.Errorf("expected trailing newline, got %q", content)
	}
	if !strings.Contains(content, "\n  \"mcpServers\": {\n    \"solidcraft\": {\n") {
		t.Errorf("expected 2-space indented mcpServers formatting, got:\n%s", content)
	}

	servers, err := ReadServers(path)
	if err != nil {
		t.Fatalf("ReadServers failed: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(servers))
	}
	var got ServerConfig
	if err := json.Unmarshal(servers["solidcraft"], &got); err != nil {
		t.Fatalf("Unmarshal server failed: %v", err)
	}
	if !reflect.DeepEqual(got, managed["solidcraft"]) {
		t.Errorf("got %+v, want %+v", got, managed["solidcraft"])
	}

	// Ensure no leftover temp files remain in .agents directory.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "mcp_config.json" {
		t.Errorf("unexpected directory entries after atomic write: %+v", entries)
	}
}

func TestPreserveUnrelatedServersAndTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_config.json")

	initial := `{
  "$schema": "https://example.com/mcp.schema.json",
  "version": 2,
  "mcpServers": {
    "nota": {
      "url": "http://127.0.0.1:3900/mcp",
      "headers": {
        "Authorization": "Bearer secret"
      },
      "disabled": true
    },
    "solidcraft": {
      "command": "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
      "args": ["mcp", "--connect", "127.0.0.1:7878"]
    }
  }
}
`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	managed := map[string]ServerConfig{
		"solidcraft": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7005"},
		},
		"deckcraft": {
			Command: "/Users/test/.local/deckcraft/deckcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7006"},
		},
	}

	if err := MergeAndWrite(path, managed, []string{"solidcraft"}); err != nil {
		t.Fatalf("MergeAndWrite failed: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("Unmarshal output failed: %v", err)
	}
	if parsed["$schema"] != "https://example.com/mcp.schema.json" {
		t.Errorf("lost top-level $schema: %v", parsed["$schema"])
	}
	if parsed["version"] != float64(2) {
		t.Errorf("lost top-level version: %v", parsed["version"])
	}

	servers, err := ReadServers(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 3 {
		t.Fatalf("expected 3 servers, got %d", len(servers))
	}

	var nota map[string]any
	if err := json.Unmarshal(servers["nota"], &nota); err != nil {
		t.Fatal(err)
	}
	if nota["url"] != "http://127.0.0.1:3900/mcp" || nota["disabled"] != true {
		t.Errorf("unrelated server fields were not preserved: %+v", nota)
	}
	headers, ok := nota["headers"].(map[string]any)
	if !ok || headers["Authorization"] != "Bearer secret" {
		t.Errorf("unrelated server nested headers not preserved: %+v", nota["headers"])
	}

	var solid ServerConfig
	if err := json.Unmarshal(servers["solidcraft"], &solid); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(solid.Args, []string{"mcp", "--connect", "127.0.0.1:7005"}) {
		t.Errorf("solidcraft args not updated: %v", solid.Args)
	}
}

func TestPruneRemovedPreviousManaged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_config.json")

	if err := MergeAndWrite(path, map[string]ServerConfig{
		"solidcraft": {Command: "solidcraft-cli", Args: []string{"mcp", "--connect", "127.0.0.1:7001"}},
		"figcraft":   {Command: "figcraft-cli", Args: []string{"mcp", "--attach", "127.0.0.1:7002"}},
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Add an unrelated server manually.
	servers, err := ReadServers(path)
	if err != nil {
		t.Fatal(err)
	}
	servers["thirdparty"] = json.RawMessage(`{"command":"other-mcp"}`)
	top := map[string]any{"mcpServers": servers}
	b, _ := json.MarshalIndent(top, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}

	// Now only solidcraft is managed, while previousManaged lists solidcraft and figcraft.
	// figcraft should be pruned; thirdparty must stay.
	err = MergeAndWrite(path, map[string]ServerConfig{
		"solidcraft": {Command: "solidcraft-cli", Args: []string{"mcp", "--connect", "127.0.0.1:7010"}},
	}, []string{"solidcraft", "figcraft"})
	if err != nil {
		t.Fatalf("MergeAndWrite failed: %v", err)
	}

	after, err := ReadServers(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after["figcraft"]; ok {
		t.Error("expected figcraft to be pruned")
	}
	if _, ok := after["thirdparty"]; !ok {
		t.Error("expected thirdparty to be preserved")
	}
	if _, ok := after["solidcraft"]; !ok {
		t.Error("expected solidcraft to remain")
	}
}

func TestEnvOmitEmptyAndNoHTMLEscaping(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp_config.json")

	managed := map[string]ServerConfig{
		"empty-env": {
			Command: "solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7001"},
			Env:     map[string]string{},
		},
		"filmcraft": {
			Command: "filmcraft-cli",
			Args:    []string{"--bridge", "127.0.0.1:7002&token=<abc>", "mcp"},
			Env: map[string]string{
				"FILMCRAFT_CONTROL_TOKEN": "a&b<c>d",
			},
		},
	}

	rendered, err := Render(path, managed, nil)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	text := string(rendered)
	if strings.Contains(text, `\u0026`) || strings.Contains(text, `\u003c`) || strings.Contains(text, `\u003e`) {
		t.Errorf("expected no HTML escaping in rendered JSON, got:\n%s", text)
	}
	if !strings.Contains(text, "127.0.0.1:7002&token=<abc>") || !strings.Contains(text, "a&b<c>d") {
		t.Errorf("expected raw <, >, & characters in output, got:\n%s", text)
	}

	var parsed struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(rendered, &parsed); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if _, hasEnv := parsed.MCPServers["empty-env"]["env"]; hasEnv {
		t.Errorf("expected empty env map to be omitted, got: %+v", parsed.MCPServers["empty-env"])
	}
	filmEnv, ok := parsed.MCPServers["filmcraft"]["env"].(map[string]any)
	if !ok || filmEnv["FILMCRAFT_CONTROL_TOKEN"] != "a&b<c>d" {
		t.Errorf("expected non-empty env on filmcraft, got: %+v", parsed.MCPServers["filmcraft"]["env"])
	}
}

func TestRenderDryRunDoesNotWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".agents", "mcp_config.json")

	managed := map[string]ServerConfig{
		"effectcraft": {
			Command: "effectcraft-cli",
			Args:    []string{"mcp", "--bridge", "127.0.0.1:7003"},
		},
	}

	preview, err := Render(path, managed, nil)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("expected Render not to create %q", path)
	}

	if err := MergeAndWrite(path, managed, nil); err != nil {
		t.Fatalf("MergeAndWrite failed: %v", err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(preview) != string(written) {
		t.Errorf("Render output differs from MergeAndWrite:\npreview:\n%s\nwritten:\n%s", preview, written)
	}
}

func TestReadServersAndErrorCases(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "missing.json")
	servers, err := ReadServers(missing)
	if err != nil {
		t.Fatalf("ReadServers on missing file returned error: %v", err)
	}
	if len(servers) != 0 {
		t.Errorf("expected empty map for missing file, got %v", servers)
	}

	invalid := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{"mcpServers": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadServers(invalid); err == nil {
		t.Error("expected error reading invalid JSON")
	}
	if _, err := Render(invalid, nil, nil); err == nil {
		t.Error("expected error rendering invalid JSON")
	}
	if err := MergeAndWrite("", map[string]ServerConfig{}, nil); err == nil {
		t.Error("expected error for empty output path")
	}
}


func TestAgentRegistryLookupAndList(t *testing.T) {
	if DefaultAgent != "antigravity" {
		t.Fatalf("DefaultAgent = %q, want %q", DefaultAgent, "antigravity")
	}

	agents := ListAgents()
	expected := map[string]struct {
		defaultPath string
		format      Format
	}{
		"antigravity": {".agents/mcp_config.json", FormatMCPServersJSON},
		"claude":      {".mcp.json", FormatMCPServersJSON},
		"codex":       {".codex/config.toml", FormatCodexTOML},
		"cursor":      {".cursor/mcp.json", FormatMCPServersJSON},
		"gemini":      {".gemini/settings.json", FormatMCPServersJSON},
		"opencode":    {"opencode.json", FormatOpenCodeJSON},
		"roo":         {".roo/mcp.json", FormatMCPServersJSON},
		"vscode":      {".vscode/mcp.json", FormatVSCodeJSON},
		"windsurf":    {"~/.codeium/windsurf/mcp_config.json", FormatMCPServersJSON},
		"zed":         {".zed/settings.json", FormatZedJSON},
	}

	if len(agents) != len(expected) {
		t.Fatalf("ListAgents returned %d agents, want %d", len(agents), len(expected))
	}

	for i, spec := range agents {
		if i > 0 && agents[i-1].Name >= spec.Name {
			t.Fatalf("ListAgents is not strictly sorted: %q >= %q", agents[i-1].Name, spec.Name)
		}
		want, ok := expected[spec.Name]
		if !ok {
			t.Fatalf("unexpected agent %q in ListAgents", spec.Name)
		}
		if spec.DefaultPath != want.defaultPath {
			t.Errorf("agent %q DefaultPath = %q, want %q", spec.Name, spec.DefaultPath, want.defaultPath)
		}
		if spec.Format != want.format {
			t.Errorf("agent %q Format = %q, want %q", spec.Name, spec.Format, want.format)
		}
	}

	aliasCases := map[string]string{
		"antigravity":    "antigravity",
		"  CLAUDE-CODE ": "claude",
		"copilot":        "vscode",
		"github-copilot": "vscode",
		"vs-code":        "vscode",
		"openai-codex":   "codex",
		"codex-cli":      "codex",
		"gemini-cli":     "gemini",
		"roocode":        "roo",
		"roo-code":       "roo",
		"windsurf":       "windsurf",
		"zed":            "zed",
		"opencode":       "opencode",
		"cursor":         "cursor",
	}
	for query, wantName := range aliasCases {
		spec, ok := LookupAgent(query)
		if !ok {
			t.Errorf("LookupAgent(%q) returned ok=false", query)
			continue
		}
		if spec.Name != wantName {
			t.Errorf("LookupAgent(%q).Name = %q, want %q", query, spec.Name, wantName)
		}
	}

	if _, ok := LookupAgent(""); ok {
		t.Error("expected LookupAgent(\"\") to return false")
	}
	if _, ok := LookupAgent("unknown-agent"); ok {
		t.Error("expected LookupAgent(\"unknown-agent\") to return false")
	}

	// Verify defensive copy on Aliases.
	claudeSpec, _ := LookupAgent("claude")
	claudeSpec.Aliases[0] = "mutated"
	claudeSpec2, _ := LookupAgent("claude-code")
	if claudeSpec2.Aliases[0] != "claude-code" {
		t.Errorf("LookupAgent leaked mutable Aliases slice: %v", claudeSpec2.Aliases)
	}
}

func TestNormalizeFormat(t *testing.T) {
	cases := map[string]Format{
		"mcp_servers_json": FormatMCPServersJSON,
		"mcpServers":       FormatMCPServersJSON,
		"mcp_servers":      FormatMCPServersJSON,
		"vscode":           FormatVSCodeJSON,
		"vscode_json":      FormatVSCodeJSON,
		"servers":          FormatVSCodeJSON,
		"opencode":         FormatOpenCodeJSON,
		"opencode_json":    FormatOpenCodeJSON,
		"zed":              FormatZedJSON,
		"zed_json":         FormatZedJSON,
		"context_servers":  FormatZedJSON,
		"codex":            FormatCodexTOML,
		"codex_toml":       FormatCodexTOML,
		"toml":             FormatCodexTOML,
	}
	for in, want := range cases {
		got, err := NormalizeFormat(in)
		if err != nil {
			t.Errorf("NormalizeFormat(%q) returned error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeFormat(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := NormalizeFormat("yaml"); err == nil {
		t.Error("expected error for unknown format \"yaml\"")
	}
}

func TestAllJSONAgentsMergeAndIsArtCraftPruning(t *testing.T) {
	dir := t.TempDir()
	managed := map[string]ServerConfig{
		"solidcraft": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7100"},
		},
		"filmcraft": {
			Command: "/Users/test/.local/filmcraft/filmcraft-cli",
			Args:    []string{"--bridge", "127.0.0.1:7101", "mcp"},
			Env: map[string]string{
				"FILMCRAFT_CONTROL_TOKEN": "tok123",
			},
		},
	}

	isArtCraft := func(name, command string) bool {
		return strings.Contains(command, "solidcraft-cli") ||
			strings.Contains(command, "figcraft-cli") ||
			strings.HasPrefix(name, "artcraft-")
	}

	// Test all mcp_servers_json agents (antigravity, claude, cursor, gemini, roo, windsurf).
	for _, agentName := range []string{"antigravity", "claude", "cursor", "gemini", "roo", "windsurf"} {
		spec, ok := LookupAgent(agentName)
		if !ok {
			t.Fatalf("missing agent %q", agentName)
		}
		target := filepath.Join(dir, agentName, filepath.Base(spec.DefaultPath))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		initial := `{
  "theme": "dark",
  "mcpServers": {
    "stale-fig": {
      "command": "/Users/test/.local/figcraft/figcraft-cli",
      "args": ["mcp", "--attach", "127.0.0.1:7999"]
    },
    "user-tool": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]
    }
  }
}`
		if err := os.WriteFile(target, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}

		// PreviousManaged is intentionally empty: stale-fig must still be pruned via IsArtCraft.
		err := MergeAndWriteWithOptions(target, managed, MergeOptions{
			Format:     spec.Format,
			IsArtCraft: isArtCraft,
		})
		if err != nil {
			t.Fatalf("%s MergeAndWriteWithOptions failed: %v", agentName, err)
		}

		raw, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s invalid output JSON: %v", agentName, err)
		}
		if doc["theme"] != "dark" {
			t.Errorf("%s lost top-level theme: %v", agentName, doc["theme"])
		}
		servers, err := ReadServersWithFormat(target, spec.Format)
		if err != nil {
			t.Fatal(err)
		}
		if _, hasStale := servers["stale-fig"]; hasStale {
			t.Errorf("%s failed to prune stale-fig via IsArtCraft", agentName)
		}
		if _, hasUser := servers["user-tool"]; !hasUser {
			t.Errorf("%s lost user-tool", agentName)
		}
		if _, hasSolid := servers["solidcraft"]; !hasSolid {
			t.Errorf("%s missing solidcraft", agentName)
		}
		if _, hasFilm := servers["filmcraft"]; !hasFilm {
			t.Errorf("%s missing filmcraft", agentName)
		}
	}
}

func TestVSCodeJSONFormatAndJSONCTrailingCommas(t *testing.T) {
	dir := t.TempDir()
	spec, _ := LookupAgent("vscode")
	path := filepath.Join(dir, spec.DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	initial := `{
  "inputs": [
    {
      "id": "api_key",
      "type": "promptString",
    },
  ],
  "servers": {
    "remote-docs": {
      "type": "http",
      "url": "https://example.com/mcp",
    },
    "old-solid": {
      "type": "stdio",
      "command": "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
      "args": ["mcp", "--connect", "127.0.0.1:7878"],
    },
  },
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	managed := map[string]ServerConfig{
		"solidcraft": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7200"},
		},
		"filmcraft": {
			Command: "/Users/test/.local/filmcraft/filmcraft-cli",
			Args:    []string{"--bridge", "127.0.0.1:7201", "mcp"},
			Env:     map[string]string{"FILMCRAFT_CONTROL_TOKEN": "secret"},
		},
	}

	err := MergeAndWriteWithOptions(path, managed, MergeOptions{
		Format: spec.Format,
		IsArtCraft: func(_, cmd string) bool {
			return strings.Contains(cmd, "solidcraft-cli")
		},
	})
	if err != nil {
		t.Fatalf("MergeAndWriteWithOptions failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal failed: %v\n%s", err, data)
	}
	if _, ok := parsed["inputs"]; !ok {
		t.Error("expected top-level inputs to be preserved")
	}

	servers := parsed["servers"].(map[string]any)
	if _, hasOld := servers["old-solid"]; hasOld {
		t.Error("expected old-solid to be pruned via IsArtCraft")
	}
	if _, hasRemote := servers["remote-docs"]; !hasRemote {
		t.Error("expected remote-docs to be preserved")
	}

	solid := servers["solidcraft"].(map[string]any)
	if solid["type"] != "stdio" {
		t.Errorf("solidcraft type = %v, want stdio", solid["type"])
	}
	if solid["command"] != "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli" {
		t.Errorf("solidcraft command = %v", solid["command"])
	}
	if _, hasEnv := solid["env"]; hasEnv {
		t.Errorf("expected empty env to be omitted on solidcraft, got %v", solid["env"])
	}

	film := servers["filmcraft"].(map[string]any)
	if film["type"] != "stdio" {
		t.Errorf("filmcraft type = %v, want stdio", film["type"])
	}
	filmEnv := film["env"].(map[string]any)
	if filmEnv["FILMCRAFT_CONTROL_TOKEN"] != "secret" {
		t.Errorf("filmcraft env = %v", filmEnv)
	}
}

func TestOpenCodeJSONFormat(t *testing.T) {
	dir := t.TempDir()
	spec, _ := LookupAgent("opencode")
	path := filepath.Join(dir, spec.DefaultPath)

	initial := `{
  "$schema": "https://opencode.ai/config.json",
  "model": "anthropic/claude-sonnet-4",
  "mcp": {
    "remote-server": {
      "type": "remote",
      "url": "https://mcp.example.com",
      "enabled": true
    },
    "stale-solidcraft": {
      "type": "local",
      "command": ["/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli", "mcp", "--connect", "127.0.0.1:7878"],
      "enabled": true
    }
  }
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	managed := map[string]ServerConfig{
		"solidcraft": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7300"},
		},
		"filmcraft": {
			Command: "/Users/test/.local/filmcraft/filmcraft-cli",
			Args:    []string{"--bridge", "127.0.0.1:7301", "mcp"},
			Env:     map[string]string{"FILMCRAFT_CONTROL_TOKEN": "tok"},
		},
	}

	err := MergeAndWriteWithOptions(path, managed, MergeOptions{
		Format: spec.Format,
		IsArtCraft: func(_, cmd string) bool {
			return strings.Contains(cmd, "solidcraft-cli")
		},
	})
	if err != nil {
		t.Fatalf("MergeAndWriteWithOptions failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if parsed["$schema"] != "https://opencode.ai/config.json" || parsed["model"] != "anthropic/claude-sonnet-4" {
		t.Errorf("lost top-level OpenCode settings: %v", parsed)
	}

	mcpMap := parsed["mcp"].(map[string]any)
	if _, hasStale := mcpMap["stale-solidcraft"]; hasStale {
		t.Error("expected stale-solidcraft to be pruned via command[0] IsArtCraft detection")
	}
	if _, hasRemote := mcpMap["remote-server"]; !hasRemote {
		t.Error("expected remote-server to be preserved")
	}

	solid := mcpMap["solidcraft"].(map[string]any)
	if solid["type"] != "local" || solid["enabled"] != true {
		t.Errorf("unexpected solidcraft metadata: %v", solid)
	}
	if _, hasEnv := solid["environment"]; hasEnv {
		t.Errorf("expected empty environment to be omitted, got %v", solid["environment"])
	}
	cmdArr := solid["command"].([]any)
	wantCmd := []string{"/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli", "mcp", "--connect", "127.0.0.1:7300"}
	if len(cmdArr) != len(wantCmd) {
		t.Fatalf("command array len = %d, want %d (%v)", len(cmdArr), len(wantCmd), cmdArr)
	}
	for i, w := range wantCmd {
		if cmdArr[i] != w {
			t.Errorf("command[%d] = %v, want %q", i, cmdArr[i], w)
		}
	}

	film := mcpMap["filmcraft"].(map[string]any)
	filmEnv := film["environment"].(map[string]any)
	if filmEnv["FILMCRAFT_CONTROL_TOKEN"] != "tok" {
		t.Errorf("filmcraft environment = %v", filmEnv)
	}
}

func TestZedJSONFormat(t *testing.T) {
	dir := t.TempDir()
	spec, _ := LookupAgent("zed")
	path := filepath.Join(dir, spec.DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	initial := `{
  "theme": "One Dark",
  "buffer_font_size": 14,
  "context_servers": {
    "user-nested": {
      "command": {
        "path": "npx",
        "args": ["-y", "user-mcp"]
      }
    },
    "stale-artcraft": {
      "command": "/Users/test/.local/vectorcraft/vectorcraft-cli",
      "args": ["mcp", "--connect", "127.0.0.1:7888"],
    },
  },
}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	managed := map[string]ServerConfig{
		"vectorcraft": {
			Command: "/Users/test/.local/vectorcraft/vectorcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7400"},
		},
	}

	err := MergeAndWriteWithOptions(path, managed, MergeOptions{
		Format: spec.Format,
		IsArtCraft: func(_, cmd string) bool {
			return strings.Contains(cmd, "vectorcraft-cli")
		},
	})
	if err != nil {
		t.Fatalf("MergeAndWriteWithOptions failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if parsed["theme"] != "One Dark" || parsed["buffer_font_size"] != float64(14) {
		t.Errorf("lost Zed top-level keys: %v", parsed)
	}

	ctxServers := parsed["context_servers"].(map[string]any)
	if _, hasStale := ctxServers["stale-artcraft"]; hasStale {
		t.Error("expected stale-artcraft to be pruned")
	}
	if _, hasUser := ctxServers["user-nested"]; !hasUser {
		t.Error("expected user-nested to be preserved")
	}
	vec := ctxServers["vectorcraft"].(map[string]any)
	if vec["command"] != "/Users/test/.local/vectorcraft/vectorcraft-cli" {
		t.Errorf("vectorcraft command = %v", vec["command"])
	}
}

func TestCodexTOMLPreserveCommentsAndQuotedNames(t *testing.T) {
	dir := t.TempDir()
	spec, _ := LookupAgent("codex")
	path := filepath.Join(dir, spec.DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	initial := `# User Codex configuration
model = "o3"
approval_policy = "on-request"

# User MCP server (must stay intact)
[mcp_servers.user-docs]
command = "npx"
args = [
  "[not-a-section]",
  "-y",
  "@example/docs-mcp",
]

[mcp_servers."solidcraft-2"]
command = "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli"
args = ["mcp", "--connect", "127.0.0.1:7878"]

[mcp_servers."solidcraft-2".env]
OLD_VAR = "stale"

[mcp_servers.'stale.fig']
command = "/Users/test/.local/figcraft/figcraft-cli"
args = ["mcp", "--attach", "127.0.0.1:7879"]

# TUI preferences (comment must survive dropping stale.fig above)
[tui]
notifications = true
prompt_note = """
[also-not-a-section]
"""

[[profiles]]
name = "default"
`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	managed := map[string]ServerConfig{
		"filmcraft": {
			Command: "/Users/test/.local/filmcraft/filmcraft-cli",
			Args:    []string{"--bridge", "127.0.0.1:7502", "mcp"},
			Env: map[string]string{
				"Z_LAST":                  "two\nlines",
				"FILMCRAFT_CONTROL_TOKEN": `a"b\c`,
				"special.key":             "val",
			},
		},
		"solidcraft-2": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7501"},
		},
		"solidcraft.v2": {
			Command: "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			Args:    []string{"mcp", "--connect", "127.0.0.1:7503"},
		},
	}

	// RenderWithOptions dry-run first.
	preview, err := RenderWithOptions(path, managed, MergeOptions{
		Format: spec.Format,
		IsArtCraft: func(_, cmd string) bool {
			return strings.Contains(cmd, "figcraft-cli") || strings.Contains(cmd, "solidcraft-cli")
		},
	})
	if err != nil {
		t.Fatalf("RenderWithOptions failed: %v", err)
	}
	beforeWrite, _ := os.ReadFile(path)
	if string(beforeWrite) != initial {
		t.Fatal("RenderWithOptions modified target file during dry-run")
	}

	err = MergeAndWriteWithOptions(path, managed, MergeOptions{
		Format: spec.Format,
		IsArtCraft: func(_, cmd string) bool {
			return strings.Contains(cmd, "figcraft-cli") || strings.Contains(cmd, "solidcraft-cli")
		},
	})
	if err != nil {
		t.Fatalf("MergeAndWriteWithOptions failed: %v", err)
	}

	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != string(preview) {
		t.Errorf("written output differs from RenderWithOptions preview:\npreview:\n%s\nwritten:\n%s", preview, written)
	}

	out := string(written)
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("expected trailing newline in TOML output")
	}

	mustContain := []string{
		`# User Codex configuration`,
		`model = "o3"`,
		`# User MCP server (must stay intact)`,
		`[mcp_servers.user-docs]`,
		`"[not-a-section]"`,
		`# TUI preferences (comment must survive dropping stale.fig above)`,
		`[tui]`,
		`[[profiles]]`,
		"[mcp_servers.filmcraft]\ncommand = \"/Users/test/.local/filmcraft/filmcraft-cli\"\nargs = [\"--bridge\", \"127.0.0.1:7502\", \"mcp\"]\n\n[mcp_servers.filmcraft.env]\nFILMCRAFT_CONTROL_TOKEN = \"a\\\"b\\\\c\"\nZ_LAST = \"two\\nlines\"\n\"special.key\" = \"val\"",
		"[mcp_servers.solidcraft-2]\ncommand = \"/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli\"\nargs = [\"mcp\", \"--connect\", \"127.0.0.1:7501\"]",
		"[mcp_servers.\"solidcraft.v2\"]\ncommand = \"/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli\"\nargs = [\"mcp\", \"--connect\", \"127.0.0.1:7503\"]",
	}
	for _, want := range mustContain {
		if !strings.Contains(out, want) {
			t.Errorf("TOML output missing expected fragment:\n%s\n\nfull output:\n%s", want, out)
		}
	}

	mustNotContain := []string{
		`[mcp_servers.'stale.fig']`,
		`OLD_VAR = "stale"`,
		`127.0.0.1:7878`,
		`127.0.0.1:7879`,
	}
	for _, forbidden := range mustNotContain {
		if strings.Contains(out, forbidden) {
			t.Errorf("TOML output still contains stale fragment %q:\n%s", forbidden, out)
		}
	}

	// Verify PreviousManaged pruning in TOML without IsArtCraft.
	prunedTOML, err := RenderWithOptions(path, map[string]ServerConfig{
		"solidcraft-2": managed["solidcraft-2"],
	}, MergeOptions{
		Format:          FormatCodexTOML,
		PreviousManaged: []string{"filmcraft", "solidcraft.v2"},
	})
	if err != nil {
		t.Fatalf("RenderWithOptions TOML PreviousManaged prune failed: %v", err)
	}
	prunedStr := string(prunedTOML)
	if strings.Contains(prunedStr, "[mcp_servers.filmcraft]") || strings.Contains(prunedStr, `[mcp_servers."solidcraft.v2"]`) {
		t.Errorf("expected PreviousManaged TOML sections to be pruned:\n%s", prunedStr)
	}
	if !strings.Contains(prunedStr, "[mcp_servers.user-docs]") || !strings.Contains(prunedStr, "[mcp_servers.solidcraft-2]") {
		t.Errorf("expected user-docs and solidcraft-2 to remain after TOML prune:\n%s", prunedStr)
	}

	// Verify sorted order of appended TOML server sections: filmcraft < solidcraft-2 < solidcraft.v2.
	idxFilm := strings.Index(out, "[mcp_servers.filmcraft]")
	idxSolid2 := strings.Index(out, "[mcp_servers.solidcraft-2]")
	idxSolidDot := strings.Index(out, `[mcp_servers."solidcraft.v2"]`)
	if !(idxFilm < idxSolid2 && idxSolid2 < idxSolidDot) {
		t.Errorf("expected sorted TOML server sections, got indices film=%d solid2=%d solid.v2=%d", idxFilm, idxSolid2, idxSolidDot)
	}
}

func TestEmptyFilesAndDryRunAndValidationErrors(t *testing.T) {
	dir := t.TempDir()

	// Empty JSON file treated as {}.
	emptyJSON := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyJSON, []byte("   \n\t "), 0o644); err != nil {
		t.Fatal(err)
	}
	renderedJSON, err := RenderWithOptions(emptyJSON, map[string]ServerConfig{
		"solidcraft": {Command: "solidcraft-cli", Args: []string{"mcp", "--connect", "127.0.0.1:7001"}},
	}, MergeOptions{Format: FormatVSCodeJSON})
	if err != nil {
		t.Fatalf("RenderWithOptions on empty JSON failed: %v", err)
	}
	if !strings.Contains(string(renderedJSON), `"servers"`) {
		t.Errorf("expected \"servers\" key in VSCode output, got:\n%s", renderedJSON)
	}

	// Empty TOML file treated as empty; dry-run on non-existent TOML creates nothing.
	missingTOML := filepath.Join(dir, ".codex", "config.toml")
	renderedTOML, err := RenderWithOptions(missingTOML, map[string]ServerConfig{
		"solidcraft": {Command: "solidcraft-cli", Args: []string{"mcp", "--connect", "127.0.0.1:7001"}},
	}, MergeOptions{Format: FormatCodexTOML})
	if err != nil {
		t.Fatalf("RenderWithOptions on missing TOML failed: %v", err)
	}
	if _, statErr := os.Stat(missingTOML); !os.IsNotExist(statErr) {
		t.Fatal("RenderWithOptions should not create missing TOML file")
	}
	if !strings.Contains(string(renderedTOML), "[mcp_servers.solidcraft]") {
		t.Errorf("unexpected TOML dry-run output:\n%s", renderedTOML)
	}

	emptyTOML := filepath.Join(dir, "empty.toml")
	if err := os.WriteFile(emptyTOML, []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MergeAndWriteWithOptions(emptyTOML, nil, MergeOptions{Format: FormatCodexTOML}); err != nil {
		t.Fatalf("MergeAndWriteWithOptions on empty TOML failed: %v", err)
	}
	gotEmpty, _ := os.ReadFile(emptyTOML)
	if len(gotEmpty) != 0 {
		t.Errorf("expected empty TOML with no managed servers to stay empty, got %q", gotEmpty)
	}

	// Malformed JSON and malformed TOML must still fail strictly.
	badTrailing := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badTrailing, []byte(`{"mcpServers": [,]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderWithOptions(badTrailing, nil, MergeOptions{Format: FormatMCPServersJSON}); err == nil {
		t.Error("expected malformed JSON [,] to fail")
	}

	badTOML := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badTOML, []byte("[mcp_servers.unclosed\ncommand = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderWithOptions(badTOML, nil, MergeOptions{Format: FormatCodexTOML}); err == nil {
		t.Error("expected malformed TOML header to fail")
	}

	if _, err := RenderWithOptions(emptyJSON, nil, MergeOptions{Format: Format("bogus")}); err == nil {
		t.Error("expected unknown format error")
	}
	if err := MergeAndWriteWithOptions("", nil, MergeOptions{Format: FormatVSCodeJSON}); err == nil {
		t.Error("expected empty path error")
	}
}
