package registry

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// AppSpec describes how an ArtCraft application and its MCP CLI are launched
// and configured.
type AppSpec struct {
	Name              string   `yaml:"name" json:"name"`
	DisplayName       string   `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	AppBin            string   `yaml:"app_bin" json:"app_bin"`
	CLIBinCandidates  []string `yaml:"cli_bin_candidates,omitempty" json:"cli_bin_candidates,omitempty"`
	ControlArgs       []string `yaml:"control_args,omitempty" json:"control_args,omitempty"`
	ControlPortEnv    string   `yaml:"control_port_env,omitempty" json:"control_port_env,omitempty"`
	TokenEnv          string   `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	MCPArgs           []string `yaml:"mcp_args,omitempty" json:"mcp_args,omitempty"`
	SupportsAllowPath bool     `yaml:"supports_allow_path,omitempty" json:"supports_allow_path,omitempty"`
	AppReadRootFlag   string   `yaml:"app_read_root_flag,omitempty" json:"app_read_root_flag,omitempty"`
	AppWriteRootFlag  string   `yaml:"app_write_root_flag,omitempty" json:"app_write_root_flag,omitempty"`
	MCPReadRootFlag   string   `yaml:"mcp_read_root_flag,omitempty" json:"mcp_read_root_flag,omitempty"`
	MCPWriteRootFlag  string   `yaml:"mcp_write_root_flag,omitempty" json:"mcp_write_root_flag,omitempty"`
	SupportsControl   bool     `yaml:"supports_control" json:"supports_control"`
	Notes             string   `yaml:"notes,omitempty" json:"notes,omitempty"`
}

var builtinSpecs = map[string]AppSpec{
	"solidcraft": {
		Name:        "solidcraft",
		DisplayName: "SolidCraft",
		AppBin:      "/Applications/SolidCraft.app/Contents/MacOS/SolidCraft",
		CLIBinCandidates: []string{
			"/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
			"/usr/local/bin/solidcraft-cli",
			"solidcraft-cli",
		},
		ControlArgs:       []string{"--control", "{{port}}"},
		MCPArgs:           []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		SupportsAllowPath: true,
		SupportsControl:   true,
		Notes:             "Auto-reads ~/Library/Application Support/SolidCraft/control/<PORT>.token on the same machine.",
	},
	"deckcraft": {
		Name:        "deckcraft",
		DisplayName: "DeckCraft",
		AppBin:      "/Applications/DeckCraft.app/Contents/MacOS/DeckCraft",
		CLIBinCandidates: []string{
			"~/.local/deckcraft/deckcraft-cli",
			"~/.local/bin/deckcraft-cli",
			"deckcraft-cli",
		},
		ControlArgs:     []string{"--control", "{{port}}"},
		ControlPortEnv:  "DECKCRAFT_CONTROL_PORT",
		MCPArgs:         []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		SupportsControl: true,
	},
	"designcraft": {
		Name:        "designcraft",
		DisplayName: "DesignCraft",
		AppBin:      "/Applications/DesignCraft.app/Contents/MacOS/DesignCraft",
		CLIBinCandidates: []string{
			"/Applications/DesignCraft.app/Contents/MacOS/designcraft-cli",
			"designcraft-cli",
		},
		ControlArgs:     []string{"--control", "{{port}}"},
		ControlPortEnv:  "DESIGNCRAFT_CONTROL_PORT",
		MCPArgs:         []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		SupportsControl: true,
	},
	"effectcraft": {
		Name:        "effectcraft",
		DisplayName: "EffectCraft",
		AppBin:      "/Applications/EffectCraft.app/Contents/MacOS/EffectCraft",
		CLIBinCandidates: []string{
			"~/.local/effectcraft/effectcraft-cli",
			"~/.local/bin/effectcraft-cli",
			"effectcraft-cli",
		},
		ControlArgs:      []string{"--control", "{{port}}"},
		ControlPortEnv:   "EFFECTCRAFT_CONTROL_PORT",
		MCPArgs:          []string{"mcp", "--bridge", "127.0.0.1:{{port}}"},
		MCPReadRootFlag:  "--automation-read-root",
		MCPWriteRootFlag: "--automation-write-root",
		SupportsControl:  true,
	},
	"figcraft": {
		Name:        "figcraft",
		DisplayName: "FigCraft",
		AppBin:      "/Applications/FigCraft.app/Contents/MacOS/FigCraft",
		CLIBinCandidates: []string{
			"~/.local/figcraft/figcraft-cli",
			"~/.local/bin/figcraft-cli",
			"figcraft-cli",
		},
		ControlArgs:      []string{"--control", "{{port}}"},
		MCPArgs:          []string{"mcp", "--attach", "127.0.0.1:{{port}}"},
		AppReadRootFlag:  "--automation-read-root",
		AppWriteRootFlag: "--automation-write-root",
		SupportsControl:  true,
	},
	"filmcraft": {
		Name:        "filmcraft",
		DisplayName: "FilmCraft",
		AppBin:      "/Applications/FilmCraft.app/Contents/MacOS/FilmCraft",
		CLIBinCandidates: []string{
			"~/.local/filmcraft/filmcraft-cli",
			"~/.local/bin/filmcraft-cli",
			"filmcraft-cli",
		},
		ControlArgs:     []string{"--control", "{{port}}"},
		ControlPortEnv:  "FILMCRAFT_CONTROL_PORT",
		TokenEnv:        "FILMCRAFT_CONTROL_TOKEN",
		MCPArgs:         []string{"--bridge", "127.0.0.1:{{port}}", "mcp"},
		SupportsControl: true,
	},
	"vectorcraft": {
		Name:        "vectorcraft",
		DisplayName: "VectorCraft",
		AppBin:      "/Applications/VectorCraft.app/Contents/MacOS/VectorCraft",
		CLIBinCandidates: []string{
			"~/.local/vectorcraft/vectorcraft-cli",
			"~/.local/bin/vectorcraft-cli",
			"vectorcraft-cli",
		},
		ControlArgs:      []string{"--control", "{{port}}"},
		ControlPortEnv:   "VECTORCRAFT_CONTROL_PORT",
		MCPArgs:          []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		AppReadRootFlag:  "--automation-read-root",
		AppWriteRootFlag: "--automation-write-root",
		SupportsControl:  true,
	},
	"cadcraft": {
		Name:             "cadcraft",
		DisplayName:      "CADCraft",
		AppBin:           "/Applications/CADCraft.app/Contents/MacOS/CADCraft",
		CLIBinCandidates: []string{"cadcraft-cli"},
		ControlArgs:      []string{"--control", "{{port}}"},
		ControlPortEnv:   "CADCRAFT_CONTROL_PORT",
		SupportsControl:  true,
		Notes:            "No default CLI installed on machine; control port only.",
	},
	"soundcraft": {
		Name:             "soundcraft",
		DisplayName:      "SoundCraft",
		AppBin:           "/Applications/SoundCraft.app/Contents/MacOS/SoundCraft",
		CLIBinCandidates: []string{"soundcraft-cli"},
		ControlArgs:      []string{"--control", "{{port}}"},
		ControlPortEnv:   "SOUNDCRAFT_CONTROL_PORT",
		SupportsControl:  true,
		Notes:            "No default CLI installed on machine; no MCP server.",
	},
	"anicraft": {
		Name:        "anicraft",
		DisplayName: "AniCraft",
		AppBin:      "/Applications/AniCraft.app/Contents/MacOS/AniCraft",
		CLIBinCandidates: []string{
			"/Applications/AniCraft.app/Contents/MacOS/anicraft-cli",
			"anicraft-cli",
		},
		MCPArgs:         []string{"mcp"},
		SupportsControl: false,
		Notes:           "Headless stdio MCP only; no --control server.",
	},
	"craft-anything": {
		Name:        "craft-anything",
		DisplayName: "Craft Anything",
		AppBin:      "/Applications/Craft Anything.app/Contents/MacOS/craft-anything",
		CLIBinCandidates: []string{
			"/Applications/Craft Anything.app/Contents/MacOS/craft-anything-cli",
			"craft-anything-cli",
		},
		MCPArgs:         []string{"mcp"},
		SupportsControl: false,
		Notes:           "Headless stdio MCP only; no --control server.",
	},
}

func cloneAppSpec(spec AppSpec) AppSpec {
	cloned := spec
	cloned.CLIBinCandidates = slices.Clone(spec.CLIBinCandidates)
	cloned.ControlArgs = slices.Clone(spec.ControlArgs)
	cloned.MCPArgs = slices.Clone(spec.MCPArgs)
	return cloned
}

// Builtin returns a deep copy of the built-in ArtCraft application registry.
func Builtin() map[string]AppSpec {
	out := make(map[string]AppSpec, len(builtinSpecs))
	for k, v := range builtinSpecs {
		out[k] = cloneAppSpec(v)
	}
	return out
}

// List returns all built-in ArtCraft applications sorted by Name.
func List() []AppSpec {
	specs := make([]AppSpec, 0, len(builtinSpecs))
	for _, v := range builtinSpecs {
		specs = append(specs, cloneAppSpec(v))
	}
	sort.Slice(specs, func(i, j int) bool {
		return specs[i].Name < specs[j].Name
	})
	return specs
}

func findOverride(key string, overrides map[string]AppSpec) (AppSpec, bool) {
	if len(overrides) == 0 {
		return AppSpec{}, false
	}
	if ovr, ok := overrides[key]; ok {
		return ovr, true
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.ToLower(strings.TrimSpace(k)) == key {
			return overrides[k], true
		}
	}
	return AppSpec{}, false
}

func mergeAppSpec(base, ovr AppSpec) AppSpec {
	merged := cloneAppSpec(base)
	if ovr.Name != "" {
		merged.Name = ovr.Name
	}
	if ovr.DisplayName != "" {
		merged.DisplayName = ovr.DisplayName
	}
	if ovr.AppBin != "" {
		merged.AppBin = ovr.AppBin
	}
	if ovr.CLIBinCandidates != nil {
		merged.CLIBinCandidates = slices.Clone(ovr.CLIBinCandidates)
	}
	if ovr.ControlArgs != nil {
		merged.ControlArgs = slices.Clone(ovr.ControlArgs)
	}
	if ovr.ControlPortEnv != "" {
		merged.ControlPortEnv = ovr.ControlPortEnv
	}
	if ovr.TokenEnv != "" {
		merged.TokenEnv = ovr.TokenEnv
	}
	if ovr.MCPArgs != nil {
		merged.MCPArgs = slices.Clone(ovr.MCPArgs)
	}
	if ovr.SupportsAllowPath {
		merged.SupportsAllowPath = true
	}
	if ovr.AppReadRootFlag != "" {
		merged.AppReadRootFlag = ovr.AppReadRootFlag
	}
	if ovr.AppWriteRootFlag != "" {
		merged.AppWriteRootFlag = ovr.AppWriteRootFlag
	}
	if ovr.MCPReadRootFlag != "" {
		merged.MCPReadRootFlag = ovr.MCPReadRootFlag
	}
	if ovr.MCPWriteRootFlag != "" {
		merged.MCPWriteRootFlag = ovr.MCPWriteRootFlag
	}
	if ovr.SupportsControl {
		merged.SupportsControl = true
	}
	if ovr.Notes != "" {
		merged.Notes = ovr.Notes
	}
	return merged
}

// Lookup resolves an application spec by name (case-insensitive) from the
// built-in registry and optional overrides. When an override matches a built-in
// entry, non-zero override fields (and true booleans) are merged onto a copy of
// the built-in spec; otherwise a custom override entry is returned directly.
func Lookup(name string, overrides map[string]AppSpec) (AppSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return AppSpec{}, false
	}

	base, hasBase := builtinSpecs[key]
	ovr, hasOvr := findOverride(key, overrides)

	switch {
	case hasBase && hasOvr:
		return mergeAppSpec(base, ovr), true
	case hasBase:
		return cloneAppSpec(base), true
	case hasOvr:
		custom := cloneAppSpec(ovr)
		if custom.Name == "" {
			custom.Name = key
		}
		return custom, true
	default:
		return AppSpec{}, false
	}
}

// ExpandHome expands a leading "~" or "~/" to the current user's home directory.
func ExpandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

// ResolveCLIBin resolves the first existing or PATH-discoverable CLI binary
// from candidates. Paths containing "/" are checked on disk (after home
// expansion); bare binary names are resolved via exec.LookPath.
func ResolveCLIBin(candidates []string) (string, bool) {
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		expanded := ExpandHome(candidate)
		if strings.Contains(expanded, "/") {
			info, err := os.Stat(expanded)
			if err == nil && !info.IsDir() {
				return expanded, true
			}
			continue
		}
		resolved, err := exec.LookPath(expanded)
		if err == nil && resolved != "" {
			return resolved, true
		}
	}
	return "", false
}

// IsArtCraftCLI reports whether command refers to a known ArtCraft application
// or CLI binary (from builtinSpecs, overrides, or /Applications/*Craft*.app
// bundles excluding ArtCraft Launcher.app).
func IsArtCraftCLI(command string, overrides map[string]AppSpec) bool {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return false
	}

	expanded := ExpandHome(trimmed)
	cleaned := filepath.Clean(expanded)
	cmdBase := normalizeBinaryName(cleaned)
	if cmdBase == "" || cmdBase == "." || cmdBase == string(filepath.Separator) {
		return false
	}

	for _, spec := range builtinSpecs {
		if matchesAppSpec(cleaned, cmdBase, spec) {
			return true
		}
	}
	for _, spec := range overrides {
		if matchesAppSpec(cleaned, cmdBase, spec) {
			return true
		}
	}

	return isArtCraftAppBundleCommand(cleaned)
}

func matchesAppSpec(cleanedCmd, cmdBase string, spec AppSpec) bool {
	if matchesBinaryRef(cleanedCmd, cmdBase, spec.AppBin) {
		return true
	}
	for _, cand := range spec.CLIBinCandidates {
		if matchesBinaryRef(cleanedCmd, cmdBase, cand) {
			return true
		}
	}
	return false
}

func matchesBinaryRef(cleanedCmd, cmdBase, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}
	expandedRef := filepath.Clean(ExpandHome(ref))
	if strings.EqualFold(cleanedCmd, expandedRef) {
		return true
	}
	refBase := normalizeBinaryName(expandedRef)
	return refBase != "" && cmdBase == refBase
}

func normalizeBinaryName(path string) string {
	base := strings.ToLower(filepath.Base(path))
	return strings.TrimSuffix(base, ".exe")
}

func isArtCraftAppBundleCommand(cleaned string) bool {
	slashed := strings.ToLower(filepath.ToSlash(cleaned))
	const appsPrefix = "/applications/"
	if !strings.HasPrefix(slashed, appsPrefix) {
		return false
	}
	rest := slashed[len(appsPrefix):]
	appIdx := strings.Index(rest, ".app/")
	if appIdx < 0 {
		return false
	}
	bundleName := rest[:appIdx+len(".app")]
	if strings.Contains(bundleName, "/") || bundleName == "artcraft launcher.app" {
		return false
	}
	if !strings.Contains(bundleName, "craft") {
		return false
	}
	afterBundle := rest[appIdx+len(".app"):]
	const macOSPrefix = "/contents/macos/"
	return strings.HasPrefix(afterBundle, macOSPrefix) && len(afterBundle) > len(macOSPrefix)
}
