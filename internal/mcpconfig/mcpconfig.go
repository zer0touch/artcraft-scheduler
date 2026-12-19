package mcpconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ServerConfig represents a stdio MCP server entry in canonical ArtCraft form.
type ServerConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// MergeOptions configures multi-agent format rendering and ArtCraft-aware pruning.
type MergeOptions struct {
	Format          Format
	PreviousManaged []string
	IsArtCraft      func(serverName, command string) bool
}

type vsCodeServerEntry struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type openCodeServerEntry struct {
	Type        string            `json:"type"`
	Command     []string          `json:"command"`
	Environment map[string]string `json:"environment,omitempty"`
	Enabled     bool              `json:"enabled"`
}

// ReadServers reads the raw mcpServers map from path. If path does not exist or
// is empty, an empty map and nil error are returned.
func ReadServers(path string) (map[string]json.RawMessage, error) {
	return ReadServersWithFormat(path, FormatMCPServersJSON)
}

// ReadServersWithFormat reads the raw server map for a JSON-based Format from path.
func ReadServersWithFormat(path string, format Format) (map[string]json.RawMessage, error) {
	resolvedFormat, err := resolveFormat(format)
	if err != nil {
		return nil, err
	}
	rootKey := resolvedFormat.RootKey()
	if rootKey == "" {
		return nil, fmt.Errorf("mcpconfig: ReadServersWithFormat does not support non-JSON format %q", resolvedFormat)
	}
	resolvedPath, err := expandHomePath(path)
	if err != nil {
		return nil, err
	}
	top, err := readTopLevel(resolvedPath)
	if err != nil {
		return nil, err
	}
	return extractServers(top, rootKey)
}

// Render merges managed server entries into the existing JSON config at path
// (if it exists) using the default Antigravity (mcpServers) format, removing any
// keys listed in previousManaged that are no longer in managed, and returns the
// formatted JSON bytes without modifying path.
func Render(path string, managed map[string]ServerConfig, previousManaged []string) ([]byte, error) {
	return RenderWithOptions(path, managed, MergeOptions{
		Format:          FormatMCPServersJSON,
		PreviousManaged: previousManaged,
	})
}

// MergeAndWrite renders the merged MCP configuration in the default Antigravity
// (mcpServers) format and atomically writes it to path, creating parent
// directories as needed.
func MergeAndWrite(path string, managed map[string]ServerConfig, previousManaged []string) error {
	return MergeAndWriteWithOptions(path, managed, MergeOptions{
		Format:          FormatMCPServersJSON,
		PreviousManaged: previousManaged,
	})
}

// RenderWithOptions merges managed server entries into the existing config at
// path using opts.Format (defaulting to FormatMCPServersJSON) and returns the
// rendered bytes without modifying path.
func RenderWithOptions(path string, managed map[string]ServerConfig, opts MergeOptions) ([]byte, error) {
	format, err := resolveFormat(opts.Format)
	if err != nil {
		return nil, err
	}

	resolvedPath, err := expandHomePath(path)
	if err != nil {
		return nil, err
	}

	if format == FormatCodexTOML {
		var existing []byte
		if strings.TrimSpace(resolvedPath) != "" {
			data, readErr := os.ReadFile(resolvedPath)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				return nil, fmt.Errorf("read %q: %w", resolvedPath, readErr)
			}
			existing = data
		}
		return mergeCodexTOML(existing, managed, opts)
	}

	rootKey := format.RootKey()
	top, err := readTopLevel(resolvedPath)
	if err != nil {
		return nil, err
	}

	existingServers, err := extractServers(top, rootKey)
	if err != nil {
		return nil, err
	}

	prevSet := make(map[string]struct{}, len(opts.PreviousManaged))
	for _, name := range opts.PreviousManaged {
		prevSet[name] = struct{}{}
	}

	mergedServers := make(map[string]json.RawMessage, len(existingServers)+len(managed))
	for name, raw := range existingServers {
		if _, isManaged := managed[name]; isManaged {
			continue
		}
		if _, wasManaged := prevSet[name]; wasManaged {
			continue
		}
		if opts.IsArtCraft != nil {
			cmd := extractCommandForFormat(format, raw)
			if opts.IsArtCraft(name, cmd) {
				continue
			}
		}
		mergedServers[name] = raw
	}

	for name, cfg := range managed {
		encoded, err := encodeServerForFormat(format, cfg)
		if err != nil {
			return nil, fmt.Errorf("encode server %q: %w", name, err)
		}
		mergedServers[name] = encoded
	}

	serversRaw, err := marshalCompactNoEscape(mergedServers)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", rootKey, err)
	}
	top[rootKey] = serversRaw

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(top); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return buf.Bytes(), nil
}

// MergeAndWriteWithOptions renders the merged MCP configuration using opts and
// atomically writes it to path, creating parent directories as needed.
func MergeAndWriteWithOptions(path string, managed map[string]ServerConfig, opts MergeOptions) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("mcpconfig: output path cannot be empty")
	}

	resolvedPath, err := expandHomePath(path)
	if err != nil {
		return err
	}

	rendered, err := RenderWithOptions(resolvedPath, managed, opts)
	if err != nil {
		return err
	}

	dir := filepath.Dir(resolvedPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}

	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(resolvedPath); statErr == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(dir, ".mcp_config.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %q: %w", tmpPath, err)
	}
	if _, err := tmp.Write(rendered); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %q: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, resolvedPath); err != nil {
		return fmt.Errorf("rename %q to %q: %w", tmpPath, resolvedPath, err)
	}
	renamed = true
	return nil
}

func resolveFormat(format Format) (Format, error) {
	if strings.TrimSpace(string(format)) == "" {
		return FormatMCPServersJSON, nil
	}
	if format.IsValid() {
		return format, nil
	}
	return NormalizeFormat(string(format))
}

func expandHomePath(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, path[2:]), nil
}

func encodeServerForFormat(format Format, cfg ServerConfig) (json.RawMessage, error) {
	switch format {
	case FormatMCPServersJSON, FormatZedJSON:
		return marshalCompactNoEscape(cfg)
	case FormatVSCodeJSON:
		return marshalCompactNoEscape(vsCodeServerEntry{
			Type:    "stdio",
			Command: cfg.Command,
			Args:    cfg.Args,
			Env:     cfg.Env,
		})
	case FormatOpenCodeJSON:
		cmd := make([]string, 0, 1+len(cfg.Args))
		if cfg.Command != "" {
			cmd = append(cmd, cfg.Command)
		}
		cmd = append(cmd, cfg.Args...)
		return marshalCompactNoEscape(openCodeServerEntry{
			Type:        "local",
			Command:     cmd,
			Environment: cfg.Env,
			Enabled:     true,
		})
	default:
		return nil, fmt.Errorf("unsupported JSON format %q", format)
	}
}

func extractCommandForFormat(format Format, raw json.RawMessage) string {
	var entry struct {
		Command json.RawMessage `json:"command"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil || len(entry.Command) == 0 {
		return ""
	}
	if format == FormatOpenCodeJSON {
		var arr []string
		if err := json.Unmarshal(entry.Command, &arr); err == nil && len(arr) > 0 {
			return arr[0]
		}
		var single string
		if err := json.Unmarshal(entry.Command, &single); err == nil {
			return single
		}
		return ""
	}
	var single string
	if err := json.Unmarshal(entry.Command, &single); err == nil {
		return single
	}
	var obj struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(entry.Command, &obj); err == nil {
		return obj.Path
	}
	return ""
}

func readTopLevel(path string) (map[string]json.RawMessage, error) {
	if strings.TrimSpace(path) == "" {
		return make(map[string]json.RawMessage), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]json.RawMessage), nil
		}
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return make(map[string]json.RawMessage), nil
	}
	cleaned := stripTrailingCommas(data)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(cleaned, &top); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	if top == nil {
		top = make(map[string]json.RawMessage)
	}
	return top, nil
}

func extractServers(top map[string]json.RawMessage, rootKey string) (map[string]json.RawMessage, error) {
	raw, ok := top[rootKey]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return make(map[string]json.RawMessage), nil
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &servers); err != nil {
		return nil, fmt.Errorf("parse %s: %w", rootKey, err)
	}
	if servers == nil {
		servers = make(map[string]json.RawMessage)
	}
	return servers, nil
}

// stripTrailingCommas removes JSONC trailing commas immediately before '}' or ']'
// outside of quoted strings, while leaving invalid leading/consecutive commas intact
// so malformed JSON remains rejected by json.Unmarshal.
func stripTrailingCommas(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	escaped := false
	var lastNonSpace byte

	for i := 0; i < len(data); i++ {
		b := data[i]
		if inString {
			out = append(out, b)
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
				lastNonSpace = '"'
			}
			continue
		}

		if b == '"' {
			inString = true
			out = append(out, b)
			continue
		}

		if b == ',' && lastNonSpace != 0 && lastNonSpace != '[' && lastNonSpace != '{' && lastNonSpace != ',' && lastNonSpace != ':' {
			j := i + 1
			for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\n' || data[j] == '\r') {
				j++
			}
			if j < len(data) && (data[j] == '}' || data[j] == ']') {
				continue
			}
		}

		out = append(out, b)
		if b != ' ' && b != '\t' && b != '\n' && b != '\r' {
			lastNonSpace = b
		}
	}
	return out
}

func marshalCompactNoEscape(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
}
