package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"artcraft-scheduler/internal/launcher"
	"artcraft-scheduler/internal/mcpconfig"
	"artcraft-scheduler/internal/ports"
)

// TestSchedulerMockApp acts as a mock ArtCraft GUI binary when
// GO_WANT_SCHEDULER_MOCK=1 is set by a test wrapper script.
func TestSchedulerMockApp(t *testing.T) {
	if os.Getenv("GO_WANT_SCHEDULER_MOCK") != "1" {
		return
	}

	args := os.Args
	sep := -1
	for i, a := range args {
		if a == "--" {
			sep = i
			break
		}
	}
	if sep < 0 {
		os.Exit(2)
	}
	appArgs := args[sep+1:]

	var port int
	for i := 0; i < len(appArgs); i++ {
		if appArgs[i] == "--control" && i+1 < len(appArgs) {
			port, _ = strconv.Atoi(appArgs[i+1])
			i++
		}
	}

	if port > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			fmt.Fprintf(os.Stderr, "mock listen error: %v\n", err)
			os.Exit(3)
		}
		defer ln.Close()

		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
	}

	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	tmp := t.TempDir()
	return NewService(&ports.Allocator{
		LockPath:        filepath.Join(tmp, "ports.lock"),
		ReservationPath: filepath.Join(tmp, "reservations.json"),
		ReservationTTL:  30 * time.Second,
	})
}

func writeMockExecutables(t *testing.T, dir string) (appBin, cliBin string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	appBin = filepath.Join(dir, "mock-artcraft-app")
	appScript := fmt.Sprintf("#!/bin/sh\nexport GO_WANT_SCHEDULER_MOCK=1\nexec %q -test.run=^TestSchedulerMockApp$ -- \"$@\"\n", exe)
	if err := os.WriteFile(appBin, []byte(appScript), 0o755); err != nil {
		t.Fatal(err)
	}

	cliBin = filepath.Join(dir, "mock-artcraft-cli")
	if err := os.WriteFile(cliBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return appBin, cliBin
}

func findFreeSubrange(t *testing.T, width int) ports.Range {
	t.Helper()
	// Find a free starting port by probing high ephemeral ports, then verify
	// enough consecutive ports are available.
	for base := 22000; base < 40000; base += width + 5 {
		ok := true
		for p := base; p < base+width; p++ {
			if !ports.IsPortAvailable(p) {
				ok = false
				break
			}
		}
		if ok {
			return ports.Range{Min: base, Max: base + width - 1}
		}
	}
	t.Fatalf("unable to find free port subrange of width %d", width)
	return ports.Range{}
}

func TestUpIdempotentRestartStatusStopAndMCPPreservation(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	logDir := filepath.Join(ws, "logs")
	appBin, cliBin := writeMockExecutables(t, binDir)
	subrange := findFreeSubrange(t, 12)

	// Seed an unrelated third-party server and an obsolete managed server in
	// .agents/mcp_config.json to verify preservation + pruning.
	mcpPath := filepath.Join(ws, ".agents", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initialMCP := `{
  "mcpServers": {
    "nota": {
      "url": "http://127.0.0.1:3900/mcp",
      "headers": {"X-Test": "1"}
    },
    "stale-craft": {
      "command": "stale-cli",
      "args": ["mcp"]
    }
  }
}
`
	if err := os.WriteFile(mcpPath, []byte(initialMCP), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(ws, ".agents", "artcraft-state.json")
	if err := launcher.SaveState(statePath, &launcher.StateFile{
		Workspace:      ws,
		ManagedServers: []string{"stale-craft"},
		Instances:      map[string]launcher.InstanceState{},
	}); err != nil {
		t.Fatal(err)
	}

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
mcp_config: ".agents/mcp_config.json"
state_file: ".agents/artcraft-state.json"
log_dir: %q
startup_timeout: "5s"
apps:
  solid-a:
    app: solidcraft
    app_bin: %q
    cli_bin: %q
  solid-b:
    app: solidcraft
    app_bin: %q
    cli_bin: %q
  filmcraft:
    app_bin: %q
    cli_bin: %q
  anicraft:
    app_bin: %q
    cli_bin: %q
`, subrange.String(), ws, logDir, appBin, cliBin, appBin, cliBin, appBin, cliBin, appBin, cliBin)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		ConfigPath: cfgPath,
		Workspace:  ws,
	}

	t.Cleanup(func() {
		_, _ = svc.Stop(opts, nil)
	})

	// 1. Initial Up: launches 4 instances (2 solidcraft, 1 filmcraft, 1 anicraft).
	res1, err := svc.Up(context.Background(), opts)
	if err != nil {
		t.Fatalf("initial Up failed: %v", err)
	}
	if len(res1.Instances) != 4 {
		t.Fatalf("expected 4 instances, got %d", len(res1.Instances))
	}

	byName1 := make(map[string]InstanceUpResult)
	for _, inst := range res1.Instances {
		byName1[inst.Name] = inst
		if inst.Reused {
			t.Errorf("expected fresh launch for %q on first Up", inst.Name)
		}
		if inst.PID <= 0 {
			t.Errorf("expected positive PID for %q", inst.Name)
		}
		if !inst.MCPConfigured {
			t.Errorf("expected MCPConfigured=true for %q", inst.Name)
		}
	}

	if byName1["solid-a"].Port == byName1["solid-b"].Port {
		t.Fatalf("expected distinct ports for solid-a and solid-b, both got %d", byName1["solid-a"].Port)
	}
	if byName1["solid-a"].Port == byName1["filmcraft"].Port {
		t.Fatalf("expected distinct ports for solid-a and filmcraft, both got %d", byName1["solid-a"].Port)
	}
	if byName1["anicraft"].Port != 0 {
		t.Errorf("expected port 0 for anicraft (no control), got %d", byName1["anicraft"].Port)
	}

	// Verify .agents/mcp_config.json contents.
	servers, err := mcpconfig.ReadServers(mcpPath)
	if err != nil {
		t.Fatalf("ReadServers failed: %v", err)
	}
	if _, ok := servers["nota"]; !ok {
		t.Error("expected unrelated server 'nota' to be preserved")
	}
	if _, ok := servers["stale-craft"]; ok {
		t.Error("expected previously managed 'stale-craft' to be pruned")
	}

	var filmMCP mcpconfig.ServerConfig
	if err := json.Unmarshal(servers["filmcraft"], &filmMCP); err != nil {
		t.Fatal(err)
	}
	if len(filmMCP.Env["FILMCRAFT_CONTROL_TOKEN"]) != 64 {
		t.Errorf("expected 64-char FILMCRAFT_CONTROL_TOKEN in filmcraft MCP env, got %q", filmMCP.Env["FILMCRAFT_CONTROL_TOKEN"])
	}
	wantFilmArgs := []string{"--bridge", fmt.Sprintf("127.0.0.1:%d", byName1["filmcraft"].Port), "mcp"}
	if !reflect.DeepEqual(filmMCP.Args, wantFilmArgs) {
		t.Errorf("filmcraft MCP args = %v, want %v", filmMCP.Args, wantFilmArgs)
	}

	var solidAMCP mcpconfig.ServerConfig
	if err := json.Unmarshal(servers["solid-a"], &solidAMCP); err != nil {
		t.Fatal(err)
	}
	wantSolidAArgs := []string{"mcp", "--connect", fmt.Sprintf("127.0.0.1:%d", byName1["solid-a"].Port), "--allow-path", ws}
	if !reflect.DeepEqual(solidAMCP.Args, wantSolidAArgs) {
		t.Errorf("solid-a MCP args = %v, want %v", solidAMCP.Args, wantSolidAArgs)
	}

	// 2. Idempotent second Up: reuses exact same PIDs and ports.
	res2, err := svc.Up(context.Background(), opts)
	if err != nil {
		t.Fatalf("second Up failed: %v", err)
	}
	for _, inst := range res2.Instances {
		if !inst.Reused {
			t.Errorf("expected %q to be reused on second Up", inst.Name)
		}
		prev := byName1[inst.Name]
		if inst.PID != prev.PID || inst.Port != prev.Port {
			t.Errorf("%q changed across idempotent Up: got (pid=%d, port=%d), want (pid=%d, port=%d)",
				inst.Name, inst.PID, inst.Port, prev.PID, prev.Port)
		}
	}

	// 3. Status check.
	stRes, err := svc.Status(opts)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(stRes.Instances) != 4 {
		t.Fatalf("expected 4 status entries, got %d", len(stRes.Instances))
	}
	for _, s := range stRes.Instances {
		if !s.Alive {
			t.Errorf("expected %q to be alive", s.Name)
		}
		if s.SupportsControl && !s.Listening {
			t.Errorf("expected control-enabled %q to be listening", s.Name)
		}
		if !s.SupportsControl && s.Listening {
			t.Errorf("expected non-control %q not to be listening", s.Name)
		}
	}

	// 4. Restart Up: spawns new PIDs.
	restartOpts := opts
	restartOpts.Restart = true
	res3, err := svc.Up(context.Background(), restartOpts)
	if err != nil {
		t.Fatalf("restart Up failed: %v", err)
	}
	for _, inst := range res3.Instances {
		if inst.Reused {
			t.Errorf("expected %q not to be reused with Restart=true", inst.Name)
		}
		if inst.PID == byName1[inst.Name].PID {
			t.Errorf("expected new PID for %q after Restart=true, still got %d", inst.Name, inst.PID)
		}
	}

	// 5. Targeted Stop ("solid-a") leaves the other 3 running.
	stopOne, err := svc.Stop(opts, []string{"solid-a"})
	if err != nil {
		t.Fatalf("Stop solid-a failed: %v", err)
	}
	if len(stopOne.Stopped) != 1 || stopOne.Stopped[0].Name != "solid-a" || !stopOne.Stopped[0].WasAlive {
		t.Errorf("unexpected targeted stop result: %+v", stopOne.Stopped)
	}
	stAfterOne, err := svc.Status(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(stAfterOne.Instances) != 3 {
		t.Fatalf("expected 3 remaining instances after stopping solid-a, got %d", len(stAfterOne.Instances))
	}

	// 6. Stop all remaining.
	stopAll, err := svc.Stop(opts, nil)
	if err != nil {
		t.Fatalf("Stop all failed: %v", err)
	}
	if len(stopAll.Stopped) != 3 {
		t.Fatalf("expected 3 stopped instances, got %d", len(stopAll.Stopped))
	}
	stAfterAll, err := svc.Status(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(stAfterAll.Instances) != 0 {
		t.Fatalf("expected 0 instances after stop all, got %d", len(stAfterAll.Instances))
	}
}

func TestDryRunDoesNotWriteFilesOrSpawn(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	subrange := findFreeSubrange(t, 6)

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
apps:
  solidcraft:
    app_bin: /nonexistent/SolidCraft
    cli_bin: /nonexistent/solidcraft-cli
  deckcraft:
    app_bin: /nonexistent/DeckCraft
    cli_bin: /nonexistent/deckcraft-cli
`, subrange.String(), ws)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Up(context.Background(), Options{
		ConfigPath: cfgPath,
		Workspace:  ws,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("DryRun Up failed: %v", err)
	}
	if !res.DryRun {
		t.Error("expected DryRun=true in result")
	}
	if len(res.Instances) != 2 {
		t.Fatalf("expected 2 planned instances, got %d", len(res.Instances))
	}
	if res.Instances[0].Port == res.Instances[1].Port {
		t.Errorf("expected distinct planned ports in DryRun, both got %d", res.Instances[0].Port)
	}
	if !strings.Contains(res.RenderedMCPConfig, `"solidcraft"`) || !strings.Contains(res.RenderedMCPConfig, `"deckcraft"`) {
		t.Errorf("unexpected RenderedMCPConfig:\n%s", res.RenderedMCPConfig)
	}

	if _, err := os.Stat(filepath.Join(ws, ".agents", "mcp_config.json")); !os.IsNotExist(err) {
		t.Error("DryRun should not write .agents/mcp_config.json")
	}
	if _, err := os.Stat(filepath.Join(ws, ".agents", "artcraft-state.json")); !os.IsNotExist(err) {
		t.Error("DryRun should not write .agents/artcraft-state.json")
	}
}

func TestPartialFailurePersistsAlreadyStartedState(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	appBin, cliBin := writeMockExecutables(t, binDir)
	subrange := findFreeSubrange(t, 6)

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
startup_timeout: "3s"
apps:
  first-ok:
    app: solidcraft
    app_bin: %q
    cli_bin: %q
  second-fail:
    app: deckcraft
    app_bin: /no/such/binary
    cli_bin: %q
`, subrange.String(), ws, appBin, cliBin, cliBin)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Options{ConfigPath: cfgPath, Workspace: ws}
	t.Cleanup(func() {
		_, _ = svc.Stop(opts, nil)
	})

	if _, err := svc.Up(context.Background(), opts); err == nil {
		t.Fatal("expected Up to fail on second-fail")
	}

	st, err := svc.Status(opts)
	if err != nil {
		t.Fatalf("Status after partial failure failed: %v", err)
	}
	if len(st.Instances) != 1 || st.Instances[0].Name != "first-ok" || !st.Instances[0].Alive {
		t.Fatalf("expected first-ok persisted and alive in state after partial failure, got %+v", st.Instances)
	}
}

func TestInitAndListApps(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()

	written, err := svc.Init(ws, "", "solidcraft,figcraft", "7100-7200", false)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	data, err := os.ReadFile(written)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `port_range: "7100-7200"`) ||
		!strings.Contains(text, "solidcraft: {}") ||
		!strings.Contains(text, "figcraft: {}") {
		t.Errorf("unexpected generated artcraft.yaml:\n%s", text)
	}

	// Without force, second Init fails.
	if _, err := svc.Init(ws, "", "", "", false); err == nil {
		t.Error("expected Init without --force to fail when file exists")
	}
	// With force, succeeds.
	if _, err := svc.Init(ws, "", "deckcraft", "", true); err != nil {
		t.Fatalf("Init with force=true failed: %v", err)
	}
	// Invalid app fails.
	if _, err := svc.Init(ws, filepath.Join(ws, "other.yaml"), "unknown-app", "", false); err == nil {
		t.Error("expected Init with unknown app to fail")
	}

	// Custom registry app in config shows up in ListApps.
	binDir := t.TempDir()
	appBin, cliBin := writeMockExecutables(t, binDir)
	customYAML := fmt.Sprintf(`apps:
  solidcraft: {}
registry:
  customcraft:
    display_name: CustomCraft
    app_bin: %q
    cli_bin_candidates: [%q]
    supports_control: true
`, appBin, cliBin)
	customCfg := filepath.Join(ws, "custom.yaml")
	if err := os.WriteFile(customCfg, []byte(customYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	apps, err := svc.ListApps(Options{ConfigPath: customCfg})
	if err != nil {
		t.Fatalf("ListApps failed: %v", err)
	}
	if len(apps) != 12 {
		t.Fatalf("expected 12 apps (11 builtin + customcraft), got %d", len(apps))
	}
	var foundCustom bool
	for _, a := range apps {
		if a.Name == "customcraft" {
			foundCustom = true
			if !a.AppInstalled || !a.CLIInstalled {
				t.Errorf("expected customcraft AppInstalled=true, CLIInstalled=true, got %+v", a)
			}
		}
	}
	if !foundCustom {
		t.Error("customcraft missing from ListApps")
	}
}

func TestMissingCLIBinProducesWarningNotFailure(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	appBin, _ := writeMockExecutables(t, binDir)
	subrange := findFreeSubrange(t, 4)

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
startup_timeout: "3s"
apps:
  solid-nocli:
    app: solidcraft
    app_bin: %q
    cli_bin: ""
registry:
  solidcraft:
    cli_bin_candidates: ["/no/such/solidcraft-cli"]
`, subrange.String(), ws, appBin)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Options{ConfigPath: cfgPath, Workspace: ws}
	t.Cleanup(func() {
		_, _ = svc.Stop(opts, nil)
	})

	res, err := svc.Up(context.Background(), opts)
	if err != nil {
		t.Fatalf("Up should not fail when CLI binary is missing, got: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Error("expected warning when CLI binary is missing")
	}
	if res.Instances[0].MCPConfigured {
		t.Error("expected MCPConfigured=false when CLI binary is missing")
	}
}


func TestDefaultAntigravityReplacesManualArtCraftAndPreservesUserServers(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	appBin, cliBin := writeMockExecutables(t, binDir)
	subrange := findFreeSubrange(t, 6)

	mcpPath := filepath.Join(ws, ".agents", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "$schema": "https://example.com/antigravity.json",
  "theme": "light",
  "mcpServers": {
    "github": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-github"]
    },
    "postgres": {
      "command": "uvx",
      "args": ["mcp-server-postgres"]
    },
    "solidcraft-legacy": {
      "command": "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
      "args": ["mcp", "--connect", "127.0.0.1:7878"]
    }
  }
}
`
	if err := os.WriteFile(mcpPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
startup_timeout: "5s"
apps:
  solidcraft:
    app_bin: %q
    cli_bin: %q
`, subrange.String(), ws, appBin, cliBin)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Options{ConfigPath: cfgPath, Workspace: ws}
	t.Cleanup(func() {
		_, _ = svc.Stop(opts, nil)
	})

	res, err := svc.Up(context.Background(), opts)
	if err != nil {
		t.Fatalf("Up failed: %v", err)
	}
	if len(res.Targets) != 1 || res.Targets[0].Agent != "antigravity" || res.Targets[0].Path != mcpPath {
		t.Fatalf("unexpected Targets: %+v", res.Targets)
	}

	raw, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if doc["$schema"] != "https://example.com/antigravity.json" || doc["theme"] != "light" {
		t.Errorf("lost top-level keys: %+v", doc)
	}

	servers, err := mcpconfig.ReadServers(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := servers["solidcraft-legacy"]; ok {
		t.Error("expected manual stale solidcraft-legacy to be replaced/pruned via IsArtCraft")
	}
	if _, ok := servers["github"]; !ok {
		t.Error("expected user server github to be preserved")
	}
	if _, ok := servers["postgres"]; !ok {
		t.Error("expected user server postgres to be preserved")
	}
	if _, ok := servers["solidcraft"]; !ok {
		t.Error("expected managed solidcraft server")
	}
}

func TestMultiAgentGenerationAndAgentOverride(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	appBin, cliBin := writeMockExecutables(t, binDir)
	subrange := findFreeSubrange(t, 8)

	// Pre-populate each of the 9 project-local agent config files with user
	// settings, comments (for codex), user MCP servers, and a stale ArtCraft entry.
	seedJSON := func(relPath, rootKey, extraTop string, remote bool) {
		p := filepath.Join(ws, relPath)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		userEntry := `"user-tool": {"command": "npx", "args": ["-y", "user-mcp"]}`
		staleEntry := `"stale-art": {"command": "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli", "args": ["mcp", "--connect", "127.0.0.1:7878"]}`
		if rootKey == "mcp" {
			userEntry = `"user-tool": {"type": "remote", "url": "https://user.example.com/mcp", "enabled": true}`
			staleEntry = `"stale-art": {"type": "local", "command": ["/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli", "mcp", "--connect", "127.0.0.1:7878"], "enabled": true}`
		}
		body := fmt.Sprintf("{\n  %s,\n  %q: {\n    %s,\n    %s\n  }\n}\n", extraTop, rootKey, userEntry, staleEntry)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	seedJSON(".agents/mcp_config.json", "mcpServers", `"customTop": "anti"`, false)
	seedJSON(".mcp.json", "mcpServers", `"customTop": "claude"`, false)
	seedJSON(".cursor/mcp.json", "mcpServers", `"customTop": "cursor"`, false)
	seedJSON(".vscode/mcp.json", "servers", `"inputs": [{"id": "tok"}]`, false)
	seedJSON(".gemini/settings.json", "mcpServers", `"theme": "GitHub"`, false)
	seedJSON("opencode.json", "mcp", `"model": "anthropic/claude-sonnet-4"`, true)
	seedJSON(".zed/settings.json", "context_servers", `"buffer_font_size": 13`, false)
	seedJSON(".roo/mcp.json", "mcpServers", `"customTop": "roo"`, false)

	codexPath := filepath.Join(ws, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o755); err != nil {
		t.Fatal(err)
	}
	codexInitial := `# Existing Codex config
model = "o3"

# User MCP tool
[mcp_servers.user-tool]
command = "npx"
args = ["-y", "user-mcp"]

[mcp_servers.stale-art]
command = "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli"
args = ["mcp", "--connect", "127.0.0.1:7878"]

# Keep this TUI note
[tui]
notifications = true
`
	if err := os.WriteFile(codexPath, []byte(codexInitial), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgYAML := fmt.Sprintf(`port_range: %q
workspace: %q
startup_timeout: "5s"
agents:
  - antigravity
  - claude
  - cursor
  - vscode
  - codex
  - gemini
  - opencode
  - zed
  - roo
apps:
  solidcraft:
    app_bin: %q
    cli_bin: %q
  filmcraft:
    app_bin: %q
    cli_bin: %q
`, subrange.String(), ws, appBin, cliBin, appBin, cliBin)

	cfgPath := filepath.Join(ws, "artcraft.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Options{ConfigPath: cfgPath, Workspace: ws}
	t.Cleanup(func() {
		_, _ = svc.Stop(opts, nil)
	})

	// 1. Dry-run renders all 9 targets without altering files.
	dryRes, err := svc.Up(context.Background(), Options{
		ConfigPath: cfgPath,
		Workspace:  ws,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("DryRun multi-agent Up failed: %v", err)
	}
	if len(dryRes.Targets) != 9 {
		t.Fatalf("expected 9 dry-run targets, got %d", len(dryRes.Targets))
	}
	for _, tgt := range dryRes.Targets {
		if tgt.RenderedConfig == "" {
			t.Errorf("expected non-empty RenderedConfig for %q", tgt.Name)
		}
	}

	// 2. Real Up writes all 9 targets preserving user entries/comments and pruning stale-art.
	res, err := svc.Up(context.Background(), opts)
	if err != nil {
		t.Fatalf("multi-agent Up failed: %v", err)
	}
	if len(res.Targets) != 9 {
		t.Fatalf("expected 9 targets, got %d", len(res.Targets))
	}

	jsonTargets := []struct {
		relPath  string
		format   mcpconfig.Format
		topKey   string
		topValue any
	}{
		{".agents/mcp_config.json", mcpconfig.FormatMCPServersJSON, "customTop", "anti"},
		{".mcp.json", mcpconfig.FormatMCPServersJSON, "customTop", "claude"},
		{".cursor/mcp.json", mcpconfig.FormatMCPServersJSON, "customTop", "cursor"},
		{".vscode/mcp.json", mcpconfig.FormatVSCodeJSON, "inputs", nil},
		{".gemini/settings.json", mcpconfig.FormatMCPServersJSON, "theme", "GitHub"},
		{"opencode.json", mcpconfig.FormatOpenCodeJSON, "model", "anthropic/claude-sonnet-4"},
		{".zed/settings.json", mcpconfig.FormatZedJSON, "buffer_font_size", float64(13)},
		{".roo/mcp.json", mcpconfig.FormatMCPServersJSON, "customTop", "roo"},
	}

	for _, jt := range jsonTargets {
		p := filepath.Join(ws, jt.relPath)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", jt.relPath, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", jt.relPath, err)
		}
		val, hasTop := doc[jt.topKey]
		if !hasTop {
			t.Errorf("%s lost top-level key %q", jt.relPath, jt.topKey)
		} else if jt.topValue != nil && val != jt.topValue {
			t.Errorf("%s top-level %q = %v, want %v", jt.relPath, jt.topKey, val, jt.topValue)
		}

		servers, err := mcpconfig.ReadServersWithFormat(p, jt.format)
		if err != nil {
			t.Fatalf("ReadServersWithFormat(%s): %v", jt.relPath, err)
		}
		if _, hasStale := servers["stale-art"]; hasStale {
			t.Errorf("%s did not prune stale-art", jt.relPath)
		}
		if _, hasUser := servers["user-tool"]; !hasUser {
			t.Errorf("%s lost user-tool", jt.relPath)
		}
		if _, hasSolid := servers["solidcraft"]; !hasSolid {
			t.Errorf("%s missing solidcraft", jt.relPath)
		}
		if _, hasFilm := servers["filmcraft"]; !hasFilm {
			t.Errorf("%s missing filmcraft", jt.relPath)
		}
	}

	codexRaw, err := os.ReadFile(codexPath)
	if err != nil {
		t.Fatal(err)
	}
	codexText := string(codexRaw)
	for _, want := range []string{
		"# Existing Codex config",
		`model = "o3"`,
		"[mcp_servers.user-tool]",
		"# Keep this TUI note",
		"[tui]",
		"[mcp_servers.solidcraft]",
		"[mcp_servers.filmcraft]",
		"[mcp_servers.filmcraft.env]",
		"FILMCRAFT_CONTROL_TOKEN",
	} {
		if !strings.Contains(codexText, want) {
			t.Errorf("codex config missing %q:\n%s", want, codexText)
		}
	}
	if strings.Contains(codexText, "[mcp_servers.stale-art]") {
		t.Errorf("codex config did not prune stale-art:\n%s", codexText)
	}

	// Status exposes ManagedTargets for all 9 paths.
	stRes, err := svc.Status(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(stRes.ManagedTargets) != 9 {
		t.Errorf("expected 9 ManagedTargets in StatusResult, got %d", len(stRes.ManagedTargets))
	}

	// 3. CLI --agent override narrows targets to just the requested agent(s).
	overrideRes, err := svc.Up(context.Background(), Options{
		ConfigPath: cfgPath,
		Workspace:  ws,
		Agents:     []string{"claude"},
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("override Up failed: %v", err)
	}
	if len(overrideRes.Targets) != 1 || overrideRes.Targets[0].Agent != "claude" {
		t.Errorf("expected single claude target on override, got %+v", overrideRes.Targets)
	}
}

func TestInitWithOptionsAgentsAndListAgents(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()

	agents := svc.ListAgents()
	if len(agents) != 10 {
		t.Fatalf("expected 10 supported agents, got %d", len(agents))
	}

	singlePath, err := svc.InitWithOptions(InitOptions{
		Workspace: ws,
		OutPath:   filepath.Join(ws, "single.yaml"),
		AppsCSV:   "solidcraft",
		AgentsCSV: "claude-code",
	})
	if err != nil {
		t.Fatalf("InitWithOptions single agent failed: %v", err)
	}
	singleRaw, _ := os.ReadFile(singlePath)
	if !strings.Contains(string(singleRaw), "agent: claude\n") {
		t.Errorf("expected agent: claude in single.yaml:\n%s", singleRaw)
	}

	multiPath, err := svc.InitWithOptions(InitOptions{
		Workspace: ws,
		OutPath:   filepath.Join(ws, "multi.yaml"),
		AppsCSV:   "solidcraft,filmcraft",
		AgentsCSV: "antigravity,vscode,codex",
	})
	if err != nil {
		t.Fatalf("InitWithOptions multi agent failed: %v", err)
	}
	multiRaw, _ := os.ReadFile(multiPath)
	for _, want := range []string{"agents:\n", "  - antigravity\n", "  - vscode\n", "  - codex\n"} {
		if !strings.Contains(string(multiRaw), want) {
			t.Errorf("expected %q in multi.yaml:\n%s", want, multiRaw)
		}
	}

	if _, err := svc.InitWithOptions(InitOptions{
		Workspace: ws,
		OutPath:   filepath.Join(ws, "bad.yaml"),
		AgentsCSV: "nonexistent-agent",
	}); err == nil {
		t.Error("expected unknown agent error from InitWithOptions")
	}
}

func TestListAppsResolvesAppBinCandidates(t *testing.T) {
	svc := newTestService(t)
	ws := t.TempDir()
	binDir := t.TempDir()
	appBin, cliBin := writeMockExecutables(t, binDir)

	cfgYAML := fmt.Sprintf(`apps:
  solidcraft: {}
registry:
  candcraft:
    display_name: CandCraft
    app_bin: /nonexistent/default/candcraft
    app_bin_candidates:
      - /nonexistent/missing/candcraft
      - %q
    cli_bin_candidates:
      - %q
    supports_control: true
`, appBin, cliBin)
	cfgPath := filepath.Join(ws, "cand.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	apps, err := svc.ListApps(Options{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("ListApps failed: %v", err)
	}

	var found bool
	for _, a := range apps {
		if a.Name == "candcraft" {
			found = true
			if a.AppBin != appBin {
				t.Errorf("candcraft AppBin = %q, want %q", a.AppBin, appBin)
			}
			if !a.AppInstalled {
				t.Errorf("expected candcraft AppInstalled=true, got false")
			}
			if a.CLIBin != cliBin || !a.CLIInstalled {
				t.Errorf("candcraft CLI = (%q, %v), want (%q, true)", a.CLIBin, a.CLIInstalled, cliBin)
			}
		}
	}
	if !found {
		t.Fatal("candcraft missing from ListApps")
	}
}
