package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"artcraft-scheduler/internal/mcpconfig"
	"artcraft-scheduler/internal/ports"
	"artcraft-scheduler/internal/registry"
)

func writeTempFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestDurationYAML(t *testing.T) {
	type holder struct {
		D Duration `yaml:"d"`
	}

	tests := []struct {
		name    string
		yaml    string
		want    time.Duration
		wantErr bool
	}{
		{name: "duration string seconds", yaml: "d: \"15s\"\n", want: 15 * time.Second},
		{name: "duration string millis", yaml: "d: \"500ms\"\n", want: 500 * time.Millisecond},
		{name: "integer seconds", yaml: "d: 25\n", want: 25 * time.Second},
		{name: "quoted integer seconds", yaml: "d: \"10\"\n", want: 10 * time.Second},
		{name: "alias", yaml: "base: &b 5s\nd: *b\n", want: 5 * time.Second},
		{name: "negative integer", yaml: "d: -1\n", wantErr: true},
		{name: "negative string", yaml: "d: \"-5s\"\n", wantErr: true},
		{name: "empty string", yaml: "d: \"\"\n", wantErr: true},
		{name: "invalid string", yaml: "d: \"not-a-dur\"\n", wantErr: true},
		{name: "mapping node", yaml: "d: {s: 1}\n", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var h holder
			err := yaml.Unmarshal([]byte(tc.yaml), &h)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (duration=%v)", h.D.Duration)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if h.D.Duration != tc.want {
				t.Fatalf("got %v, want %v", h.D.Duration, tc.want)
			}

			out, err := yaml.Marshal(h)
			if err != nil {
				t.Fatalf("marshal error: %v", err)
			}
			if !strings.Contains(string(out), tc.want.String()) {
				t.Fatalf("marshaled YAML %q does not contain %q", string(out), tc.want.String())
			}
		})
	}
}

func TestFindConfigFileOrder(t *testing.T) {
	dir := t.TempDir()

	if _, err := FindConfigFile(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ErrNotExist on empty dir, got %v", err)
	}

	// Lowest priority: .agents/artcraft.yml
	p4 := writeTempFile(t, dir, filepath.Join(".agents", "artcraft.yml"), "apps: [solidcraft]\n")
	got, err := FindConfigFile(dir)
	if err != nil || got != p4 {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, p4)
	}

	// Next priority: .agents/artcraft.yaml
	p3 := writeTempFile(t, dir, filepath.Join(".agents", "artcraft.yaml"), "apps: [solidcraft]\n")
	got, err = FindConfigFile(dir)
	if err != nil || got != p3 {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, p3)
	}

	// Next priority: artcraft.yml
	p2 := writeTempFile(t, dir, "artcraft.yml", "apps: [solidcraft]\n")
	got, err = FindConfigFile(dir)
	if err != nil || got != p2 {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, p2)
	}

	// Highest priority: artcraft.yaml
	p1 := writeTempFile(t, dir, "artcraft.yaml", "apps: [solidcraft]\n")
	got, err = FindConfigFile(dir)
	if err != nil || got != p1 {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, p1)
	}
}

func TestLoadDefaultsAndSequenceApps(t *testing.T) {
	dir := t.TempDir()
	cfgPath := writeTempFile(t, dir, "artcraft.yaml", `
apps:
  - solidcraft
  - name: fig-main
    type: figcraft
    read_roots: ["./assets"]
    write_roots: ["./out"]
    extra_app_args: ["--headless"]
    extra_mcp_args: ["--verbose"]
`)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.PortRange != ports.DefaultRange() {
		t.Errorf("PortRange = %+v, want %+v", cfg.PortRange, ports.DefaultRange())
	}
	if cfg.Workspace != dir {
		t.Errorf("Workspace = %q, want %q", cfg.Workspace, dir)
	}
	if cfg.MCPConfig != ".agents/mcp_config.json" {
		t.Errorf("MCPConfig = %q", cfg.MCPConfig)
	}
	if cfg.StateFile != ".agents/artcraft-state.json" {
		t.Errorf("StateFile = %q", cfg.StateFile)
	}
	if cfg.LogDir != os.TempDir() {
		t.Errorf("LogDir = %q, want %q", cfg.LogDir, os.TempDir())
	}
	if cfg.StartupTimeout.Duration != 15*time.Second {
		t.Errorf("StartupTimeout = %v, want 15s", cfg.StartupTimeout.Duration)
	}

	resolved, err := cfg.Resolve("", nil, 0)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if len(resolved.Apps) != 2 {
		t.Fatalf("expected 2 resolved apps, got %d", len(resolved.Apps))
	}

	solid := resolved.Apps[0]
	if solid.Name != "solidcraft" || solid.App != "solidcraft" {
		t.Errorf("solid = %+v", solid)
	}
	wantSolidAllow := []string{dir}
	if !reflect.DeepEqual(solid.AllowPaths, wantSolidAllow) {
		t.Errorf("solid.AllowPaths = %v, want %v", solid.AllowPaths, wantSolidAllow)
	}
	wantSolidMCP := []string{"mcp", "--connect", "127.0.0.1:{{port}}", "--allow-path", dir}
	if !reflect.DeepEqual(solid.MCPArgs, wantSolidMCP) {
		t.Errorf("solid.MCPArgs = %v, want %v", solid.MCPArgs, wantSolidMCP)
	}

	fig := resolved.Apps[1]
	if fig.Name != "fig-main" || fig.App != "figcraft" {
		t.Errorf("fig = %+v", fig)
	}
	wantFigControl := []string{
		"--control", "{{port}}",
		"--automation-read-root", filepath.Join(dir, "assets"),
		"--automation-write-root", filepath.Join(dir, "out"),
		"--headless",
	}
	if !reflect.DeepEqual(fig.ControlArgs, wantFigControl) {
		t.Errorf("fig.ControlArgs = %v, want %v", fig.ControlArgs, wantFigControl)
	}
	wantFigMCP := []string{"mcp", "--attach", "127.0.0.1:{{port}}", "--verbose"}
	if !reflect.DeepEqual(fig.MCPArgs, wantFigMCP) {
		t.Errorf("fig.MCPArgs = %v, want %v", fig.MCPArgs, wantFigMCP)
	}
}

func TestLoadMapSyntaxMultiInstanceAndAllowPathsEmpty(t *testing.T) {
	dir := t.TempDir()
	wsDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatalf("mkdir wsDir: %v", err)
	}

	cfgPath := writeTempFile(t, dir, "artcraft.yaml", `
workspace: ./proj
port_range: "7000-7500"
startup_timeout: 20s
mcp_config: custom/mcp.json
state_file: custom/state.json
log_dir: ./logs
apps:
  solid-a:
    app: solidcraft
    port: 7878
    allow_paths: []
    env:
      FOO: bar
  solid-b:
    app: solidcraft
    port_range:
      min: 7100
      max: 7200
    allow_paths:
      - ./models
  effect-1:
    app: effectcraft
    read_roots:
      - ./in
    write_roots:
      - ./out
  disabled-app:
    app: solidcraft
    enabled: false
  solid-b-disabled-dup:
    name: solid-a
    app: solidcraft
    enabled: false
`)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	resolved, err := cfg.Resolve("", nil, 0)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if resolved.Workspace != wsDir {
		t.Errorf("Workspace = %q, want %q", resolved.Workspace, wsDir)
	}
	if resolved.PortRange != (ports.Range{Min: 7000, Max: 7500}) {
		t.Errorf("PortRange = %+v", resolved.PortRange)
	}
	if resolved.StartupTimeout != 20*time.Second {
		t.Errorf("StartupTimeout = %v", resolved.StartupTimeout)
	}
	if resolved.MCPConfigPath != filepath.Join(wsDir, "custom", "mcp.json") {
		t.Errorf("MCPConfigPath = %q", resolved.MCPConfigPath)
	}
	if resolved.StateFilePath != filepath.Join(wsDir, "custom", "state.json") {
		t.Errorf("StateFilePath = %q", resolved.StateFilePath)
	}
	if resolved.LogDir != filepath.Join(wsDir, "logs") {
		t.Errorf("LogDir = %q", resolved.LogDir)
	}

	if len(resolved.Apps) != 3 {
		t.Fatalf("expected 3 enabled apps, got %d", len(resolved.Apps))
	}

	// Preserve map declaration order: solid-a, solid-b, effect-1.
	a0 := resolved.Apps[0]
	if a0.Name != "solid-a" || a0.Port != 7878 {
		t.Errorf("a0 = %+v", a0)
	}
	if a0.PortRange != (ports.Range{Min: 7000, Max: 7500}) {
		t.Errorf("a0.PortRange = %+v", a0.PortRange)
	}
	if len(a0.AllowPaths) != 0 {
		t.Errorf("a0.AllowPaths = %v, want empty", a0.AllowPaths)
	}
	wantA0MCP := []string{"mcp", "--connect", "127.0.0.1:{{port}}"}
	if !reflect.DeepEqual(a0.MCPArgs, wantA0MCP) {
		t.Errorf("a0.MCPArgs = %v, want %v", a0.MCPArgs, wantA0MCP)
	}
	if a0.Env["FOO"] != "bar" {
		t.Errorf("a0.Env = %v", a0.Env)
	}

	a1 := resolved.Apps[1]
	if a1.Name != "solid-b" || a1.PortRange != (ports.Range{Min: 7100, Max: 7200}) {
		t.Errorf("a1 = %+v", a1)
	}
	wantA1Allow := []string{filepath.Join(wsDir, "models")}
	if !reflect.DeepEqual(a1.AllowPaths, wantA1Allow) {
		t.Errorf("a1.AllowPaths = %v, want %v", a1.AllowPaths, wantA1Allow)
	}

	a2 := resolved.Apps[2]
	if a2.Name != "effect-1" || a2.App != "effectcraft" {
		t.Errorf("a2 = %+v", a2)
	}
	wantA2MCP := []string{
		"mcp", "--bridge", "127.0.0.1:{{port}}",
		"--automation-read-root", filepath.Join(wsDir, "in"),
		"--automation-write-root", filepath.Join(wsDir, "out"),
	}
	if !reflect.DeepEqual(a2.MCPArgs, wantA2MCP) {
		t.Errorf("a2.MCPArgs = %v, want %v", a2.MCPArgs, wantA2MCP)
	}
}

func TestResolveRuntimeOverridesAndCustomRegistry(t *testing.T) {
	dir := t.TempDir()
	wsOverride := t.TempDir()
	fakeCLI := writeTempFile(t, dir, "bin/custom-cli", "#!/bin/sh\n")

	cfgPath := writeTempFile(t, dir, "artcraft.yaml", `
registry:
  solidcraft:
    app_bin: /custom/SolidCraft
  my-tool:
    display_name: My Tool
    app_bin: /opt/my-tool/bin/my-tool
    cli_bin_candidates:
      - ` + fakeCLI + `
    control_args: ["--listen", "{{port}}"]
    mcp_args: ["mcp", "--port", "{{port}}"]
    supports_control: true
    supports_allow_path: true
apps:
  solidcraft:
    cli_bin: /override/solidcraft-cli
  tool-one:
    app: my-tool
    token: secret-token
`)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	prOverride := ports.Range{Min: 8200, Max: 8300}
	resolved, err := cfg.Resolve(wsOverride, &prOverride, 45*time.Second)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if resolved.Workspace != wsOverride {
		t.Errorf("Workspace = %q, want %q", resolved.Workspace, wsOverride)
	}
	if resolved.PortRange != prOverride {
		t.Errorf("PortRange = %+v, want %+v", resolved.PortRange, prOverride)
	}
	if resolved.StartupTimeout != 45*time.Second {
		t.Errorf("StartupTimeout = %v, want 45s", resolved.StartupTimeout)
	}

	if len(resolved.Apps) != 2 {
		t.Fatalf("expected 2 apps, got %d", len(resolved.Apps))
	}

	solid := resolved.Apps[0]
	if solid.AppBin != "/custom/SolidCraft" {
		t.Errorf("solid.AppBin = %q, want /custom/SolidCraft", solid.AppBin)
	}
	if solid.CLIBin != "/override/solidcraft-cli" {
		t.Errorf("solid.CLIBin = %q, want /override/solidcraft-cli", solid.CLIBin)
	}
	if solid.PortRange != prOverride {
		t.Errorf("solid.PortRange = %+v, want %+v", solid.PortRange, prOverride)
	}

	tool := resolved.Apps[1]
	if tool.Name != "tool-one" || tool.App != "my-tool" {
		t.Errorf("tool = %+v", tool)
	}
	if tool.CLIBin != fakeCLI {
		t.Errorf("tool.CLIBin = %q, want %q", tool.CLIBin, fakeCLI)
	}
	if tool.Token != "secret-token" {
		t.Errorf("tool.Token = %q, want secret-token", tool.Token)
	}
	wantToolMCP := []string{"mcp", "--port", "{{port}}", "--allow-path", wsOverride}
	if !reflect.DeepEqual(tool.MCPArgs, wantToolMCP) {
		t.Errorf("tool.MCPArgs = %v, want %v", tool.MCPArgs, wantToolMCP)
	}
}

func TestInvalidConfigs(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
			t.Fatal("expected error for missing file")
		}
	})

	t.Run("invalid port range in yaml", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", "port_range: \"9000-7000\"\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for invalid port_range")
		}
	})

	t.Run("invalid apps syntax", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", "apps: 123\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for scalar apps")
		}
	})

	t.Run("duplicate enabled instance names", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
apps:
  - name: dup
    app: solidcraft
  - name: dup
    app: figcraft
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate error, got %v", err)
		}
	})

	t.Run("unknown app", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", "apps: [nonexistent-craft]\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "unknown app") {
			t.Fatalf("expected unknown app error, got %v", err)
		}
	})

	t.Run("invalid instance port", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
apps:
  solidcraft:
    port: 70000
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "invalid port") {
			t.Fatalf("expected invalid port error, got %v", err)
		}
	})

	t.Run("invalid per-instance port range", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
apps:
  solidcraft:
    port_range:
      min: 8000
      max: 7000
`)
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for invalid per-instance port_range")
		}
	})
}

func TestResolveAgentTargetsAndOverrides(t *testing.T) {
	t.Run("default antigravity target", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", "apps: [solidcraft]\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		wantTargets := []ResolvedTarget{
			{
				Name:   "antigravity",
				Agent:  "antigravity",
				Path:   filepath.Join(dir, ".agents", "mcp_config.json"),
				Format: mcpconfig.FormatMCPServersJSON,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, wantTargets) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, wantTargets)
		}
		if resolved.MCPConfigPath != resolved.Targets[0].Path {
			t.Fatalf("MCPConfigPath = %q, want %q", resolved.MCPConfigPath, resolved.Targets[0].Path)
		}
	})

	t.Run("single agent field does not get hijacked by defaulted mcp_config", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agent: claude
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		want := []ResolvedTarget{
			{
				Name:   "claude",
				Agent:  "claude",
				Path:   filepath.Join(dir, ".mcp.json"),
				Format: mcpconfig.FormatMCPServersJSON,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, want) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, want)
		}
		if resolved.MCPConfigPath != filepath.Join(dir, ".mcp.json") {
			t.Fatalf("MCPConfigPath = %q, want .mcp.json", resolved.MCPConfigPath)
		}
	})

	t.Run("agents scalar form", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents: codex
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		want := []ResolvedTarget{
			{
				Name:   "codex",
				Agent:  "codex",
				Path:   filepath.Join(dir, ".codex", "config.toml"),
				Format: mcpconfig.FormatCodexTOML,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, want) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, want)
		}
	})

	t.Run("agents sequence with strings custom object and disabled", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  - antigravity
  - copilot
  - name: disabled-zed
    agent: zed
    enabled: false
  - name: custom-toml
    path: ./custom/codex.toml
    format: toml
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		want := []ResolvedTarget{
			{
				Name:   "antigravity",
				Agent:  "antigravity",
				Path:   filepath.Join(dir, ".agents", "mcp_config.json"),
				Format: mcpconfig.FormatMCPServersJSON,
			},
			{
				Name:   "copilot",
				Agent:  "vscode",
				Path:   filepath.Join(dir, ".vscode", "mcp.json"),
				Format: mcpconfig.FormatVSCodeJSON,
			},
			{
				Name:   "custom-toml",
				Agent:  "custom-toml",
				Path:   filepath.Join(dir, "custom", "codex.toml"),
				Format: mcpconfig.FormatCodexTOML,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, want) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, want)
		}
	})

	t.Run("agents mapping preserves order and overrides", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  zed: {}
  opencode: null
  my-vscode:
    agent: vscode
    path: .vscode/custom.json
  custom-json:
    path: ./out/servers.json
    format: vscode
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		want := []ResolvedTarget{
			{
				Name:   "zed",
				Agent:  "zed",
				Path:   filepath.Join(dir, ".zed", "settings.json"),
				Format: mcpconfig.FormatZedJSON,
			},
			{
				Name:   "opencode",
				Agent:  "opencode",
				Path:   filepath.Join(dir, "opencode.json"),
				Format: mcpconfig.FormatOpenCodeJSON,
			},
			{
				Name:   "my-vscode",
				Agent:  "vscode",
				Path:   filepath.Join(dir, ".vscode", "custom.json"),
				Format: mcpconfig.FormatVSCodeJSON,
			},
			{
				Name:   "custom-json",
				Agent:  "custom-json",
				Path:   filepath.Join(dir, "out", "servers.json"),
				Format: mcpconfig.FormatVSCodeJSON,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, want) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, want)
		}
	})

	t.Run("ResolveWithOptions CLI agent overrides", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agent: zed
registry:
  mycraft:
    app_bin: /opt/mycraft
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.ResolveWithOptions(ResolveOptions{
			Agents: []string{" cursor , claude-code ", "codex"},
		})
		if err != nil {
			t.Fatalf("ResolveWithOptions failed: %v", err)
		}
		want := []ResolvedTarget{
			{
				Name:   "cursor",
				Agent:  "cursor",
				Path:   filepath.Join(dir, ".cursor", "mcp.json"),
				Format: mcpconfig.FormatMCPServersJSON,
			},
			{
				Name:   "claude-code",
				Agent:  "claude",
				Path:   filepath.Join(dir, ".mcp.json"),
				Format: mcpconfig.FormatMCPServersJSON,
			},
			{
				Name:   "codex",
				Agent:  "codex",
				Path:   filepath.Join(dir, ".codex", "config.toml"),
				Format: mcpconfig.FormatCodexTOML,
			},
		}
		if !reflect.DeepEqual(resolved.Targets, want) {
			t.Fatalf("Targets = %+v, want %+v", resolved.Targets, want)
		}
		if resolved.MCPConfigPath != filepath.Join(dir, ".cursor", "mcp.json") {
			t.Errorf("MCPConfigPath = %q, want cursor path", resolved.MCPConfigPath)
		}
		if !reflect.DeepEqual(resolved.Registry, map[string]registry.AppSpec{
			"mycraft": {AppBin: "/opt/mycraft"},
		}) {
			t.Errorf("Registry = %+v", resolved.Registry)
		}
	})

	t.Run("legacy mcp_config compatibility across single and multi targets", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
mcp_config: legacy/custom_mcp.json
agents: [antigravity, claude]
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		resolved, err := cfg.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if resolved.Targets[0].Path != filepath.Join(dir, "legacy", "custom_mcp.json") {
			t.Errorf("antigravity target path = %q, want legacy/custom_mcp.json", resolved.Targets[0].Path)
		}
		if resolved.Targets[1].Path != filepath.Join(dir, ".mcp.json") {
			t.Errorf("claude target path = %q, want .mcp.json", resolved.Targets[1].Path)
		}

		// CLI override to claude should use claude's default path, not legacy mcp_config.
		cliClaude, err := cfg.ResolveWithOptions(ResolveOptions{Agents: []string{"claude"}})
		if err != nil {
			t.Fatalf("ResolveWithOptions claude failed: %v", err)
		}
		if cliClaude.Targets[0].Path != filepath.Join(dir, ".mcp.json") {
			t.Errorf("CLI claude target path = %q, want .mcp.json", cliClaude.Targets[0].Path)
		}

		// Single YAML target with explicit mcp_config inherits mcp_config.
		pSingle := writeTempFile(t, dir, "single.yaml", `
mcp_config: legacy/claude_mcp.json
agent: claude
apps: [solidcraft]
`)
		cfgSingle, err := Load(pSingle)
		if err != nil {
			t.Fatalf("Load single failed: %v", err)
		}
		resSingle, err := cfgSingle.Resolve("", nil, 0)
		if err != nil {
			t.Fatalf("Resolve single failed: %v", err)
		}
		if resSingle.Targets[0].Path != filepath.Join(dir, "legacy", "claude_mcp.json") {
			t.Errorf("single claude target path = %q, want legacy/claude_mcp.json", resSingle.Targets[0].Path)
		}
	})
}

func TestInvalidAgentConfigs(t *testing.T) {
	t.Run("both agent and agents set", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agent: claude
agents: [cursor]
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "both") {
			t.Fatalf("expected conflict error, got %v", err)
		}
	})

	t.Run("unknown agent without path and format", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agent: unknown-ide
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "unknown coding agent") {
			t.Fatalf("expected unknown coding agent error, got %v", err)
		}
	})

	t.Run("unknown agent with only path missing format", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  - name: custom-ide
    path: .custom/mcp.json
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "unknown coding agent") {
			t.Fatalf("expected unknown coding agent error, got %v", err)
		}
	})

	t.Run("invalid format override", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  - name: custom-ide
    path: .custom/mcp.ini
    format: ini_file
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "unknown format") {
			t.Fatalf("expected unknown format error, got %v", err)
		}
	})

	t.Run("duplicate target names", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  - claude
  - name: claude
    path: .other/mcp.json
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate target error, got %v", err)
		}
	})

	t.Run("duplicate target paths", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  - claude
  - claude-code
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "duplicate target path") {
			t.Fatalf("expected duplicate target path error, got %v", err)
		}
	})

	t.Run("all agents disabled", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", `
agents:
  claude:
    enabled: false
apps: [solidcraft]
`)
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if _, err := cfg.Resolve("", nil, 0); err == nil || !strings.Contains(err.Error(), "no enabled") {
			t.Fatalf("expected no enabled targets error, got %v", err)
		}
	})

	t.Run("invalid agents yaml syntax", func(t *testing.T) {
		dir := t.TempDir()
		p := writeTempFile(t, dir, "artcraft.yaml", "agents: 123\n")
		if _, err := Load(p); err == nil {
			t.Fatal("expected error for invalid agents node")
		}
	})
}

func TestResolveAppBinCandidatesAndOverride(t *testing.T) {
	dir := t.TempDir()
	candBin := writeTempFile(t, dir, "bin/cand-app", "#!/bin/sh\n")
	overrideBin := filepath.Join(dir, "explicit-override")

	cfgPath := writeTempFile(t, dir, "artcraft.yaml", fmt.Sprintf(`
registry:
  cand-app:
    display_name: Candidate App
    app_bin: /nonexistent/default-cand-app
    app_bin_candidates:
      - /nonexistent/first-candidate
      - %q
    supports_control: false
apps:
  from-cand:
    app: cand-app
  from-override:
    app: cand-app
    app_bin: %q
`, candBin, overrideBin))

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	resolved, err := cfg.ResolveWithOptions(ResolveOptions{})
	if err != nil {
		t.Fatalf("ResolveWithOptions failed: %v", err)
	}
	if len(resolved.Apps) != 2 {
		t.Fatalf("expected 2 resolved apps, got %d", len(resolved.Apps))
	}

	if got := resolved.Apps[0].AppBin; got != candBin {
		t.Errorf("from-cand AppBin = %q, want %q", got, candBin)
	}
	if got := resolved.Apps[1].AppBin; got != overrideBin {
		t.Errorf("from-override AppBin = %q, want %q", got, overrideBin)
	}

	resolved.Registry["cand-app"].AppBinCandidates[0] = "mutated"
	if cfg.Registry["cand-app"].AppBinCandidates[0] == "mutated" {
		t.Error("ResolveWithOptions aliased Registry AppBinCandidates")
	}
}
