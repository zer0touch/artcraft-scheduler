package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"artcraft-scheduler/internal/ports"
)

const (
	defaultStartupTimeout = 15 * time.Second
	defaultStopTimeout    = 5 * time.Second
	maxLogTailBytes       = 4096
	maxLogTailLines       = 20
)

// InstanceState records the runtime metadata of a managed application instance.
type InstanceState struct {
	Name            string `json:"name"`
	App             string `json:"app"`
	Port            int    `json:"port,omitempty"`
	PID             int    `json:"pid,omitempty"`
	Token           string `json:"token,omitempty"`
	LogFile         string `json:"log_file,omitempty"`
	AppBin          string `json:"app_bin,omitempty"`
	SupportsControl bool   `json:"supports_control"`
	StartedAt       string `json:"started_at,omitempty"`
}

// StateFile represents the persisted state file (.agents/artcraft-state.json).
type StateFile struct {
	Workspace      string                   `json:"workspace"`
	UpdatedAt      string                   `json:"updated_at"`
	ManagedServers []string                 `json:"managed_servers,omitempty"`
	ManagedTargets map[string][]string      `json:"managed_targets,omitempty"`
	Instances      map[string]InstanceState `json:"instances"`
}

// PreviousManagedForTarget returns a copy of the previously managed MCP server
// names recorded for targetPath. For backwards compatibility with v1 state
// files that predate ManagedTargets, it falls back to ManagedServers when
// ManagedTargets is nil or empty.
func (st *StateFile) PreviousManagedForTarget(targetPath string) []string {
	if st == nil {
		return nil
	}
	if len(st.ManagedTargets) == 0 {
		return slices.Clone(st.ManagedServers)
	}
	return slices.Clone(st.ManagedTargets[targetPath])
}

// LaunchRequest configures launching a detached ArtCraft application process.
type LaunchRequest struct {
	Name            string
	App             string
	AppBin          string
	Args            []string
	Env             map[string]string
	Port            int
	SupportsControl bool
	ControlPortEnv  string
	TokenEnv        string
	Token           string
	LogDir          string
	StartupTimeout  time.Duration
	DryRun          bool
}

// LoadState reads a StateFile from path. If path does not exist, an initialized
// empty StateFile is returned.
func LoadState(path string) (*StateFile, error) {
	if strings.TrimSpace(path) == "" {
		return &StateFile{
			Instances: make(map[string]InstanceState),
		}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &StateFile{
				Instances: make(map[string]InstanceState),
			}, nil
		}
		return nil, fmt.Errorf("read state %q: %w", path, err)
	}

	var st StateFile
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse state %q: %w", path, err)
	}
	if st.Instances == nil {
		st.Instances = make(map[string]InstanceState)
	}
	return &st, nil
}

// SaveState atomically writes st to path, creating parent directories with 0755.
func SaveState(path string, st *StateFile) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("launcher: state path cannot be empty")
	}
	if st == nil {
		return errors.New("launcher: state cannot be nil")
	}

	toWrite := *st
	if toWrite.Instances == nil {
		toWrite.Instances = make(map[string]InstanceState)
	}
	toWrite.ManagedServers = slices.Clone(st.ManagedServers)
	if len(st.ManagedTargets) > 0 {
		clonedTargets := make(map[string][]string, len(st.ManagedTargets))
		for k, v := range st.ManagedTargets {
			clonedTargets[k] = slices.Clone(v)
		}
		toWrite.ManagedTargets = clonedTargets
	} else {
		toWrite.ManagedTargets = nil
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(&toWrite); err != nil {
		return fmt.Errorf("encode state: %w", err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create state dir %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".artcraft-state.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp state file %q: %w", tmpPath, err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp state file %q: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp state file %q: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename state file %q to %q: %w", tmpPath, path, err)
	}
	renamed = true
	return nil
}

// ExpandTemplates substitutes {{key}} placeholders in args using vars in a
// single pass so replacement values containing braces are not re-expanded.
func ExpandTemplates(args []string, vars map[string]string) []string {
	if args == nil {
		return nil
	}
	out := make([]string, len(args))
	if len(vars) == 0 {
		copy(out, args)
		return out
	}

	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, "{{"+k+"}}", vars[k])
	}
	replacer := strings.NewReplacer(pairs...)

	for i, arg := range args {
		out[i] = replacer.Replace(arg)
	}
	return out
}

// GenerateHexToken returns a cryptographically random hex-encoded token of
// numBytes random bytes (e.g. 32 bytes -> 64 hex characters).
func GenerateHexToken(numBytes int) (string, error) {
	if numBytes <= 0 {
		return "", fmt.Errorf("launcher: numBytes must be > 0, got %d", numBytes)
	}
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// IsProcessAlive reports whether pid refers to a currently running process.
func IsProcessAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

// CheckInstance checks whether the instance process is alive and, for
// control-enabled instances with a positive port, whether 127.0.0.1:Port is
// accepting TCP connections.
func CheckInstance(st InstanceState) (alive bool, listening bool) {
	alive = IsProcessAlive(st.PID)
	if st.SupportsControl && st.Port > 0 {
		listening = ports.IsPortListening("127.0.0.1", st.Port, 200*time.Millisecond)
	}
	return alive, listening
}

// StartDetached validates the target binary, spawns a detached session leader
// process, waits for control port readiness when applicable, and returns the
// resulting InstanceState.
func StartDetached(ctx context.Context, req LaunchRequest) (*InstanceState, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.App)
	}
	if name == "" {
		return nil, errors.New("launcher: instance name cannot be empty")
	}

	logDir := strings.TrimSpace(req.LogDir)
	if logDir == "" {
		logDir = os.TempDir()
	}
	logPath := filepath.Join(logDir, buildLogFilename(name, req.Port))
	startedAt := time.Now().UTC().Format(time.RFC3339)

	if req.DryRun {
		return &InstanceState{
			Name:            name,
			App:             req.App,
			Port:            req.Port,
			PID:             0,
			Token:           req.Token,
			LogFile:         logPath,
			AppBin:          req.AppBin,
			SupportsControl: req.SupportsControl,
			StartedAt:       startedAt,
		}, nil
	}

	resolvedBin, err := resolveBinary(req.AppBin)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, fmt.Errorf("create log directory %q: %w", logDir, err)
	}

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file %q: %w", logPath, err)
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("open %s: %w", os.DevNull, err)
	}

	cmd := exec.Command(resolvedBin, req.Args...)
	cmd.Stdin = devNull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = buildEnv(os.Environ(), req)

	startErr := cmd.Start()
	_ = devNull.Close()
	_ = logFile.Close()
	if startErr != nil {
		return nil, fmt.Errorf("start %q: %w", resolvedBin, startErr)
	}

	pid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	state := &InstanceState{
		Name:            name,
		App:             req.App,
		Port:            req.Port,
		PID:             pid,
		Token:           req.Token,
		LogFile:         logPath,
		AppBin:          resolvedBin,
		SupportsControl: req.SupportsControl,
		StartedAt:       startedAt,
	}

	if !req.SupportsControl || req.Port <= 0 {
		select {
		case err := <-waitCh:
			if err != nil {
				return nil, fmt.Errorf("%s exited immediately (%v); log=%s\n%s", name, err, logPath, readLogTail(logPath))
			}
		default:
		}
		return state, nil
	}

	timeout := req.StartupTimeout
	if timeout <= 0 {
		timeout = defaultStartupTimeout
	}

	if err := waitForReady(ctx, pid, req.Port, timeout, waitCh); err != nil {
		killSpawned(pid)
		return nil, fmt.Errorf("%s failed readiness on 127.0.0.1:%d (%w); log=%s\n%s", name, req.Port, err, logPath, readLogTail(logPath))
	}

	return state, nil
}

// StopInstance terminates a running instance with SIGTERM, falling back to
// SIGKILL if the process does not exit within timeout.
func StopInstance(st InstanceState, timeout time.Duration) error {
	if !IsProcessAlive(st.PID) {
		return nil
	}
	if timeout <= 0 {
		timeout = defaultStopTimeout
	}

	signalProcessOrGroup(st.PID, syscall.SIGTERM)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !IsProcessAlive(st.PID) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}

	if !IsProcessAlive(st.PID) {
		return nil
	}

	signalProcessOrGroup(st.PID, syscall.SIGKILL)
	killDeadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(killDeadline) {
		if !IsProcessAlive(st.PID) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	if IsProcessAlive(st.PID) {
		return fmt.Errorf("process %d (%s) still alive after SIGKILL", st.PID, st.Name)
	}
	return nil
}

func waitForReady(ctx context.Context, pid, port int, timeout time.Duration, waitCh <-chan error) error {
	if ports.IsPortListening("127.0.0.1", port, 200*time.Millisecond) {
		return nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("timed out after %s", timeout)
		case err := <-waitCh:
			if err != nil {
				return fmt.Errorf("process %d exited early: %w", pid, err)
			}
			// A zero exit may happen if a wrapper forked a background child;
			// keep polling until the port comes up or the timeout fires.
			waitCh = nil
		case <-ticker.C:
			if ports.IsPortListening("127.0.0.1", port, 200*time.Millisecond) {
				return nil
			}
		}
	}
}

func resolveBinary(bin string) (string, error) {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return "", errors.New("launcher: app_bin cannot be empty")
	}
	if strings.Contains(bin, "/") {
		info, err := os.Stat(bin)
		if err != nil {
			return "", fmt.Errorf("app_bin %q not accessible: %w", bin, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("app_bin %q is a directory", bin)
		}
		return bin, nil
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("app_bin %q not found in PATH: %w", bin, err)
	}
	return resolved, nil
}

func buildEnv(base []string, req LaunchRequest) []string {
	merged := make(map[string]string, len(base)+len(req.Env)+2)
	for _, entry := range base {
		if k, v, ok := strings.Cut(entry, "="); ok {
			merged[k] = v
		}
	}
	for k, v := range req.Env {
		if k != "" {
			merged[k] = v
		}
	}
	if req.ControlPortEnv != "" && req.Port > 0 {
		merged[req.ControlPortEnv] = strconv.Itoa(req.Port)
	}
	if req.TokenEnv != "" && req.Token != "" {
		merged[req.TokenEnv] = req.Token
	}

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out
}

func buildLogFilename(name string, port int) string {
	safe := sanitizeFilePart(name)
	if port > 0 {
		return fmt.Sprintf("artcraft-%s-%d.log", safe, port)
	}
	return fmt.Sprintf("artcraft-%s.log", safe)
}

func sanitizeFilePart(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "app"
	}
	return out
}

func signalProcessOrGroup(pid int, sig syscall.Signal) {
	if pid <= 0 {
		return
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
		_ = syscall.Kill(-pid, sig)
	}
	_ = syscall.Kill(pid, sig)
}

func killSpawned(pid int) {
	if !IsProcessAlive(pid) {
		return
	}
	signalProcessOrGroup(pid, syscall.SIGTERM)
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !IsProcessAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	signalProcessOrGroup(pid, syscall.SIGKILL)
}

func readLogTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("(unable to read log: %v)", err)
	}
	if len(data) == 0 {
		return "(log is empty)"
	}
	if len(data) > maxLogTailBytes {
		data = data[len(data)-maxLogTailBytes:]
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "(log is empty)"
	}
	lines := strings.Split(text, "\n")
	if len(lines) > maxLogTailLines {
		lines = lines[len(lines)-maxLogTailLines:]
	}
	return strings.Join(lines, "\n")
}
