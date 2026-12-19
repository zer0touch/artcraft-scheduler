package launcher

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess acts as a lightweight mock ArtCraft binary when
// GO_WANT_HELPER_PROCESS=1 is set in the environment.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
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
	helperArgs := args[sep+1:]

	var (
		mode          string
		port          int
		delay         time.Duration
		ignoreSigterm bool
	)
	for i := 0; i < len(helperArgs); i++ {
		switch helperArgs[i] {
		case "--mode":
			if i+1 < len(helperArgs) {
				mode = helperArgs[i+1]
				i++
			}
		case "--control":
			if i+1 < len(helperArgs) {
				port, _ = strconv.Atoi(helperArgs[i+1])
				i++
			}
		case "--delay":
			if i+1 < len(helperArgs) {
				delay, _ = time.ParseDuration(helperArgs[i+1])
				i++
			}
		case "--ignore-sigterm":
			ignoreSigterm = true
		}
	}

	if ignoreSigterm {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
	}

	switch mode {
	case "crash":
		fmt.Fprintln(os.Stderr, "booting helper")
		fmt.Fprintln(os.Stderr, "fatal error: missing GPU context")
		os.Exit(2)

	case "hang":
		fmt.Fprintln(os.Stdout, "helper sleeping without binding control port")
		time.Sleep(10 * time.Second)
		os.Exit(0)

	case "nocontrol":
		fmt.Fprintln(os.Stdout, "helper running stdio mode")
		time.Sleep(10 * time.Second)
		os.Exit(0)

	case "listen":
		if delay > 0 {
			time.Sleep(delay)
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			fmt.Fprintf(os.Stderr, "listen failed: %v\n", err)
			os.Exit(3)
		}
		defer ln.Close()

		fmt.Fprintf(os.Stdout, "listening port=%d env_port=%s env_token=%s custom=%s\n",
			port,
			os.Getenv("TEST_CONTROL_PORT"),
			os.Getenv("TEST_CONTROL_TOKEN"),
			os.Getenv("CUSTOM_VAR"),
		)

		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()

		time.Sleep(10 * time.Second)
		os.Exit(0)

	default:
		os.Exit(0)
	}
}

func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to reserve free ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestLoadAndSaveState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".agents", "artcraft-state.json")

	// Missing file yields initialized empty state.
	st, err := LoadState(path)
	if err != nil {
		t.Fatalf("LoadState missing failed: %v", err)
	}
	if st.Instances == nil || len(st.Instances) != 0 {
		t.Fatalf("expected initialized empty Instances map, got %+v", st.Instances)
	}

	st.Workspace = dir
	st.UpdatedAt = "2026-12-10T18:56:00Z"
	st.ManagedServers = []string{"solidcraft", "filmcraft"}
	st.Instances["solidcraft"] = InstanceState{
		Name:            "solidcraft",
		App:             "solidcraft",
		Port:            7001,
		PID:             12345,
		LogFile:         "/tmp/artcraft-solidcraft-7001.log",
		AppBin:          "/Applications/SolidCraft.app/Contents/MacOS/SolidCraft",
		SupportsControl: true,
		StartedAt:       "2026-12-10T18:56:00Z",
	}

	if err := SaveState(path, st); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}

	loaded, err := LoadState(path)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	if !reflect.DeepEqual(loaded, st) {
		t.Errorf("roundtrip mismatch:\ngot:  %+v\nwant: %+v", loaded, st)
	}

	if err := SaveState("", st); err == nil {
		t.Error("expected error for empty SaveState path")
	}
	if err := SaveState(path, nil); err == nil {
		t.Error("expected error for nil StateFile")
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(badPath); err == nil {
		t.Error("expected error loading invalid JSON")
	}
}

func TestManagedTargetsRoundTripAndPreviousManagedFallback(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, ".agents", "legacy-state.json")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}

	legacyJSON := `{
  "workspace": "/tmp/ws",
  "updated_at": "2026-12-10T18:56:00Z",
  "managed_servers": ["solidcraft", "filmcraft"],
  "instances": {}
}
`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	legacyState, err := LoadState(legacyPath)
	if err != nil {
		t.Fatalf("LoadState legacy failed: %v", err)
	}
	if legacyState.ManagedTargets != nil {
		t.Fatalf("expected nil ManagedTargets for legacy state, got %+v", legacyState.ManagedTargets)
	}

	antigravityTarget := filepath.Join(dir, ".agents", "mcp_config.json")
	cursorTarget := filepath.Join(dir, ".cursor", "mcp.json")
	codexTarget := filepath.Join(dir, ".codex", "config.toml")

	gotLegacy := legacyState.PreviousManagedForTarget(antigravityTarget)
	wantLegacy := []string{"solidcraft", "filmcraft"}
	if !reflect.DeepEqual(gotLegacy, wantLegacy) {
		t.Fatalf("legacy PreviousManagedForTarget got %v, want %v", gotLegacy, wantLegacy)
	}
	// Mutating returned slice must not mutate state.
	gotLegacy[0] = "mutated"
	if !reflect.DeepEqual(legacyState.ManagedServers, wantLegacy) {
		t.Fatalf("PreviousManagedForTarget aliased ManagedServers: %v", legacyState.ManagedServers)
	}

	// Empty non-nil ManagedTargets should also fall back to ManagedServers.
	legacyState.ManagedTargets = map[string][]string{}
	if got := legacyState.PreviousManagedForTarget(cursorTarget); !reflect.DeepEqual(got, wantLegacy) {
		t.Fatalf("empty ManagedTargets fallback got %v, want %v", got, wantLegacy)
	}

	// Nil receiver should be safe.
	var nilState *StateFile
	if got := nilState.PreviousManagedForTarget(antigravityTarget); got != nil {
		t.Fatalf("expected nil for nil StateFile, got %v", got)
	}

	// Round-trip persistence of ManagedTargets.
	v2Path := filepath.Join(dir, ".agents", "artcraft-state.json")
	st := &StateFile{
		Workspace:      dir,
		UpdatedAt:      "2026-12-11T05:31:15Z",
		ManagedServers: []string{"solidcraft", "filmcraft"},
		ManagedTargets: map[string][]string{
			antigravityTarget: {"solidcraft", "filmcraft"},
			cursorTarget:      {"solidcraft"},
		},
		Instances: map[string]InstanceState{},
	}
	if err := SaveState(v2Path, st); err != nil {
		t.Fatalf("SaveState v2 failed: %v", err)
	}

	loaded, err := LoadState(v2Path)
	if err != nil {
		t.Fatalf("LoadState v2 failed: %v", err)
	}
	if !reflect.DeepEqual(loaded, st) {
		t.Fatalf("ManagedTargets roundtrip mismatch:\ngot:  %+v\nwant: %+v", loaded, st)
	}

	if got := loaded.PreviousManagedForTarget(antigravityTarget); !reflect.DeepEqual(got, []string{"solidcraft", "filmcraft"}) {
		t.Errorf("antigravity target servers = %v, want [solidcraft filmcraft]", got)
	}
	if got := loaded.PreviousManagedForTarget(cursorTarget); !reflect.DeepEqual(got, []string{"solidcraft"}) {
		t.Errorf("cursor target servers = %v, want [solidcraft]", got)
	}
	if got := loaded.PreviousManagedForTarget(codexTarget); got != nil {
		t.Errorf("untracked codex target servers = %v, want nil", got)
	}

	// Mutating returned slice must not mutate ManagedTargets.
	gotCursor := loaded.PreviousManagedForTarget(cursorTarget)
	gotCursor[0] = "changed"
	if loaded.ManagedTargets[cursorTarget][0] != "solidcraft" {
		t.Errorf("PreviousManagedForTarget aliased ManagedTargets: %v", loaded.ManagedTargets[cursorTarget])
	}
}

func TestExpandTemplates(t *testing.T) {
	if got := ExpandTemplates(nil, map[string]string{"port": "7001"}); got != nil {
		t.Errorf("expected nil for nil input, got %v", got)
	}

	args := []string{
		"--control", "{{port}}",
		"--workspace", "{{workspace}}",
		"--token", "{{token}}",
		"--name", "{{name}}",
	}
	vars := map[string]string{
		"port":      "7012",
		"workspace": "/tmp/{{token}}-ws",
		"token":     "deadbeef",
		"name":      "solid-1",
	}
	got := ExpandTemplates(args, vars)
	want := []string{
		"--control", "7012",
		"--workspace", "/tmp/{{token}}-ws",
		"--token", "deadbeef",
		"--name", "solid-1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if args[1] != "{{port}}" {
		t.Errorf("ExpandTemplates mutated input slice: %v", args)
	}
}

func TestGenerateHexToken(t *testing.T) {
	tok1, err := GenerateHexToken(32)
	if err != nil {
		t.Fatalf("GenerateHexToken failed: %v", err)
	}
	if len(tok1) != 64 {
		t.Fatalf("expected 64 hex chars, got %d (%q)", len(tok1), tok1)
	}
	tok2, err := GenerateHexToken(32)
	if err != nil {
		t.Fatal(err)
	}
	if tok1 == tok2 {
		t.Fatalf("expected distinct random tokens, got %q", tok1)
	}
	if _, err := GenerateHexToken(0); err == nil {
		t.Error("expected error for numBytes=0")
	}
}

func TestStartDetachedDryRun(t *testing.T) {
	logDir := filepath.Join(t.TempDir(), "logs")
	st, err := StartDetached(context.Background(), LaunchRequest{
		Name:            "filmcraft",
		App:             "filmcraft",
		AppBin:          "/nonexistent/binary",
		Port:            7055,
		SupportsControl: true,
		Token:           "abc123",
		LogDir:          logDir,
		DryRun:          true,
	})
	if err != nil {
		t.Fatalf("DryRun returned error: %v", err)
	}
	if st.PID != 0 {
		t.Errorf("expected PID 0 on DryRun, got %d", st.PID)
	}
	if st.Port != 7055 || st.Token != "abc123" {
		t.Errorf("unexpected state: %+v", st)
	}
	if _, err := os.Stat(logDir); !os.IsNotExist(err) {
		t.Errorf("DryRun should not create logDir %q", logDir)
	}
}

func TestStartDetachedSuccessCheckAndStop(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	port := freeTestPort(t)
	logDir := t.TempDir()
	token, err := GenerateHexToken(32)
	if err != nil {
		t.Fatal(err)
	}

	args := ExpandTemplates([]string{
		"-test.run=^TestHelperProcess$",
		"--",
		"--mode", "listen",
		"--delay", "100ms",
		"--control", "{{port}}",
	}, map[string]string{
		"port": strconv.Itoa(port),
	})

	st, err := StartDetached(context.Background(), LaunchRequest{
		Name:            "solid-a",
		App:             "solidcraft",
		AppBin:          exe,
		Args:            args,
		Env:             map[string]string{"GO_WANT_HELPER_PROCESS": "1", "CUSTOM_VAR": "hello"},
		Port:            port,
		SupportsControl: true,
		ControlPortEnv:  "TEST_CONTROL_PORT",
		TokenEnv:        "TEST_CONTROL_TOKEN",
		Token:           token,
		LogDir:          logDir,
		StartupTimeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartDetached failed: %v", err)
	}
	t.Cleanup(func() {
		_ = StopInstance(*st, 500*time.Millisecond)
	})

	if st.PID <= 0 {
		t.Fatalf("expected positive PID, got %d", st.PID)
	}
	alive, listening := CheckInstance(*st)
	if !alive || !listening {
		t.Fatalf("expected alive=true, listening=true; got alive=%v listening=%v", alive, listening)
	}

	// Verify log captured env vars injected into the child process.
	time.Sleep(50 * time.Millisecond)
	logBytes, err := os.ReadFile(st.LogFile)
	if err != nil {
		t.Fatalf("ReadFile log failed: %v", err)
	}
	logText := string(logBytes)
	if !strings.Contains(logText, fmt.Sprintf("env_port=%d", port)) ||
		!strings.Contains(logText, "env_token="+token) ||
		!strings.Contains(logText, "custom=hello") {
		t.Errorf("unexpected log output:\n%s", logText)
	}

	if err := StopInstance(*st, 2*time.Second); err != nil {
		t.Fatalf("StopInstance failed: %v", err)
	}
	aliveAfter, listeningAfter := CheckInstance(*st)
	if aliveAfter || listeningAfter {
		t.Errorf("expected stopped instance, got alive=%v listening=%v", aliveAfter, listeningAfter)
	}
}

func TestStopInstanceSIGKILLFallback(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	port := freeTestPort(t)
	logDir := t.TempDir()

	st, err := StartDetached(context.Background(), LaunchRequest{
		Name:            "stubborn",
		App:             "solidcraft",
		AppBin:          exe,
		Args:            []string{"-test.run=^TestHelperProcess$", "--", "--mode", "listen", "--ignore-sigterm", "--control", strconv.Itoa(port)},
		Env:             map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		Port:            port,
		SupportsControl: true,
		LogDir:          logDir,
		StartupTimeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartDetached failed: %v", err)
	}
	t.Cleanup(func() {
		_ = StopInstance(*st, 100*time.Millisecond)
	})

	if err := StopInstance(*st, 150*time.Millisecond); err != nil {
		t.Fatalf("StopInstance SIGKILL fallback failed: %v", err)
	}
	if IsProcessAlive(st.PID) {
		t.Fatalf("expected process %d to be killed via SIGKILL fallback", st.PID)
	}
}

func TestStartDetachedEarlyCrashIncludesLogTail(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	port := freeTestPort(t)
	logDir := t.TempDir()

	start := time.Now()
	_, err = StartDetached(context.Background(), LaunchRequest{
		Name:            "crasher",
		App:             "effectcraft",
		AppBin:          exe,
		Args:            []string{"-test.run=^TestHelperProcess$", "--", "--mode", "crash"},
		Env:             map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		Port:            port,
		SupportsControl: true,
		LogDir:          logDir,
		StartupTimeout:  5 * time.Second,
	})
	if err == nil {
		t.Fatal("expected StartDetached to fail on early crash")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("early crash took too long to detect: %s", time.Since(start))
	}
	msg := err.Error()
	if !strings.Contains(msg, filepath.Join(logDir, fmt.Sprintf("artcraft-crasher-%d.log", port))) {
		t.Errorf("expected error to include log path, got: %s", msg)
	}
	if !strings.Contains(msg, "missing GPU context") {
		t.Errorf("expected error to include log tail, got: %s", msg)
	}
}

func TestStartDetachedTimeoutKillsChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	port := freeTestPort(t)
	logDir := t.TempDir()

	_, err = StartDetached(context.Background(), LaunchRequest{
		Name:            "hanger",
		App:             "figcraft",
		AppBin:          exe,
		Args:            []string{"-test.run=^TestHelperProcess$", "--", "--mode", "hang"},
		Env:             map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		Port:            port,
		SupportsControl: true,
		LogDir:          logDir,
		StartupTimeout:  300 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected StartDetached to time out")
	}
	msg := err.Error()
	if !strings.Contains(msg, "timed out") {
		t.Errorf("expected timeout in error message, got: %s", msg)
	}
	if !strings.Contains(msg, "helper sleeping without binding control port") {
		t.Errorf("expected log tail in timeout error, got: %s", msg)
	}
}

func TestStartDetachedNoControlAndInvalidBinary(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()

	st, err := StartDetached(context.Background(), LaunchRequest{
		Name:            "anicraft",
		App:             "anicraft",
		AppBin:          exe,
		Args:            []string{"-test.run=^TestHelperProcess$", "--", "--mode", "nocontrol"},
		Env:             map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		SupportsControl: false,
		LogDir:          logDir,
	})
	if err != nil {
		t.Fatalf("StartDetached (no control) failed: %v", err)
	}
	t.Cleanup(func() {
		_ = StopInstance(*st, 500*time.Millisecond)
	})

	alive, listening := CheckInstance(*st)
	if !alive || listening {
		t.Errorf("expected alive=true, listening=false; got alive=%v listening=%v", alive, listening)
	}
	if err := StopInstance(*st, 1*time.Second); err != nil {
		t.Fatalf("StopInstance failed: %v", err)
	}

	if _, err := StartDetached(context.Background(), LaunchRequest{
		Name:   "missing",
		App:    "solidcraft",
		AppBin: "/no/such/binary/here",
		LogDir: logDir,
	}); err == nil {
		t.Error("expected error for nonexistent AppBin")
	}
}

func TestResolveBinaryAndIsProcessAlive(t *testing.T) {
	dir := t.TempDir()
	binFile := filepath.Join(dir, "mock-app")
	if err := os.WriteFile(binFile, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := resolveBinary(binFile)
	if err != nil {
		t.Fatalf("resolveBinary(%q) failed: %v", binFile, err)
	}
	if got != binFile {
		t.Errorf("resolveBinary(%q) = %q, want %q", binFile, got, binFile)
	}

	if _, err := resolveBinary(""); err == nil {
		t.Error("expected error for empty app_bin")
	}
	if _, err := resolveBinary(dir); err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Errorf("expected directory error, got: %v", err)
	}

	// Windows-style paths with backslashes must be treated as paths (os.Stat),
	// not passed to exec.LookPath, even when evaluated cross-platform.
	for _, winPath := range []string{`C:\Program Files\SolidCraft\SolidCraft.exe`, `.\app.exe`} {
		_, err := resolveBinary(winPath)
		if err == nil || !strings.Contains(err.Error(), "not accessible") {
			t.Errorf("resolveBinary(%q) = %v, want 'not accessible' error", winPath, err)
		}
	}

	// Bare binary names fall back to exec.LookPath.
	_, err = resolveBinary("definitely-missing-artcraft-binary-xyz")
	if err == nil || !strings.Contains(err.Error(), "not found in PATH") {
		t.Errorf("expected 'not found in PATH' error for bare name, got: %v", err)
	}

	if IsProcessAlive(0) {
		t.Error("IsProcessAlive(0) should be false")
	}
	if IsProcessAlive(-42) {
		t.Error("IsProcessAlive(-42) should be false")
	}
	if !IsProcessAlive(os.Getpid()) {
		t.Errorf("IsProcessAlive(os.Getpid()=%d) should be true", os.Getpid())
	}
}
