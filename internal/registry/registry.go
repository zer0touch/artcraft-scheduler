package registry

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	AppBinCandidates  []string `yaml:"app_bin_candidates,omitempty" json:"app_bin_candidates,omitempty"`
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

var darwinSpecs = map[string]AppSpec{
	"solidcraft": {
		Name:        "solidcraft",
		DisplayName: "SolidCraft",
		AppBin:      "/Applications/SolidCraft.app/Contents/MacOS/SolidCraft",
		AppBinCandidates: []string{
			"/Applications/SolidCraft.app/Contents/MacOS/SolidCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/DeckCraft.app/Contents/MacOS/DeckCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/DesignCraft.app/Contents/MacOS/DesignCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/EffectCraft.app/Contents/MacOS/EffectCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/FigCraft.app/Contents/MacOS/FigCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/FilmCraft.app/Contents/MacOS/FilmCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/VectorCraft.app/Contents/MacOS/VectorCraft",
		},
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
		Name:        "cadcraft",
		DisplayName: "CADCraft",
		AppBin:      "/Applications/CADCraft.app/Contents/MacOS/CADCraft",
		AppBinCandidates: []string{
			"/Applications/CADCraft.app/Contents/MacOS/CADCraft",
		},
		CLIBinCandidates: []string{"cadcraft-cli"},
		ControlArgs:      []string{"--control", "{{port}}"},
		ControlPortEnv:   "CADCRAFT_CONTROL_PORT",
		SupportsControl:  true,
		Notes:            "No default CLI installed on machine; control port only.",
	},
	"soundcraft": {
		Name:        "soundcraft",
		DisplayName: "SoundCraft",
		AppBin:      "/Applications/SoundCraft.app/Contents/MacOS/SoundCraft",
		AppBinCandidates: []string{
			"/Applications/SoundCraft.app/Contents/MacOS/SoundCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/AniCraft.app/Contents/MacOS/AniCraft",
		},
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
		AppBinCandidates: []string{
			"/Applications/Craft Anything.app/Contents/MacOS/craft-anything",
		},
		CLIBinCandidates: []string{
			"/Applications/Craft Anything.app/Contents/MacOS/craft-anything-cli",
			"craft-anything-cli",
		},
		MCPArgs:         []string{"mcp"},
		SupportsControl: false,
		Notes:           "Headless stdio MCP only; no --control server.",
	},
}

func specsForOS(goos string) map[string]AppSpec {
	out := make(map[string]AppSpec, len(darwinSpecs))
	for k, base := range darwinSpecs {
		spec := cloneAppSpec(base)
		app := spec.Name
		cli := app + "-cli"
		display := spec.DisplayName

		switch goos {
		case "darwin":
			// Keep exact macOS bundle paths and CLI candidates.
		case "windows":
			defaultApp := fmt.Sprintf(`%%LOCALAPPDATA%%\Programs\%s\%s.exe`, display, display)
			spec.AppBin = defaultApp
			spec.AppBinCandidates = []string{
				defaultApp,
				fmt.Sprintf(`%%LOCALAPPDATA%%\ArtCraft\%s\%s.exe`, display, display),
				fmt.Sprintf(`%%ProgramFiles%%\%s\%s.exe`, display, display),
				fmt.Sprintf(`%%USERPROFILE%%\.local\%s\%s.exe`, app, app),
				fmt.Sprintf("%s.exe", display),
				fmt.Sprintf("%s.exe", app),
			}
			spec.CLIBinCandidates = []string{
				fmt.Sprintf(`%%LOCALAPPDATA%%\Programs\%s\%s.exe`, display, cli),
				fmt.Sprintf(`%%LOCALAPPDATA%%\ArtCraft\%s\%s.exe`, display, cli),
				fmt.Sprintf(`%%ProgramFiles%%\%s\%s.exe`, display, cli),
				fmt.Sprintf(`%%USERPROFILE%%\.local\%s\%s.exe`, app, cli),
				fmt.Sprintf(`%%USERPROFILE%%\.local\bin\%s.exe`, cli),
				fmt.Sprintf("%s.exe", cli),
			}
		default:
			// Linux and other Unix-like platforms.
			spec.AppBin = fmt.Sprintf("~/.local/bin/%s", app)
			spec.AppBinCandidates = []string{
				fmt.Sprintf("~/.local/%s/%s", app, app),
				fmt.Sprintf("~/.local/share/%s/%s", app, app),
				fmt.Sprintf("~/.local/bin/%s", app),
				fmt.Sprintf("/opt/%s/%s", display, app),
				fmt.Sprintf("/usr/local/bin/%s", app),
				fmt.Sprintf("/usr/bin/%s", app),
				app,
			}
			spec.CLIBinCandidates = []string{
				fmt.Sprintf("~/.local/%s/%s", app, cli),
				fmt.Sprintf("~/.local/share/%s/%s", app, cli),
				fmt.Sprintf("~/.local/bin/%s", cli),
				fmt.Sprintf("/opt/%s/%s", display, cli),
				fmt.Sprintf("/usr/local/bin/%s", cli),
				fmt.Sprintf("/usr/bin/%s", cli),
				cli,
			}
		}

		out[k] = spec
	}
	return out
}

var (
	builtinSpecs = specsForOS(runtime.GOOS)
	allOSSpecs   = []map[string]AppSpec{
		specsForOS("darwin"),
		specsForOS("linux"),
		specsForOS("windows"),
	}
)

func cloneAppSpec(spec AppSpec) AppSpec {
	cloned := spec
	cloned.AppBinCandidates = slices.Clone(spec.AppBinCandidates)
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
	if ovr.AppBinCandidates != nil {
		merged.AppBinCandidates = slices.Clone(ovr.AppBinCandidates)
	} else if ovr.AppBin != "" {
		merged.AppBinCandidates = []string{ovr.AppBin}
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

// ExpandEnvAndHome expands a leading "~", "~/", or "~\" to the current user's
// home directory and expands non-empty Windows-style %VAR% environment variables.
func ExpandEnvAndHome(path string) string {
	if path == "" {
		return ""
	}
	expanded := path
	if expanded == "~" || strings.HasPrefix(expanded, "~/") || strings.HasPrefix(expanded, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if expanded == "~" {
				expanded = home
			} else {
				rest := strings.ReplaceAll(expanded[2:], `\`, "/")
				expanded = filepath.Join(home, filepath.FromSlash(rest))
			}
		}
	}
	return expandPercentEnvVars(expanded)
}

// ExpandHome expands a leading "~", "~/", or "~\" to the current user's home
// directory and expands non-empty Windows-style %VAR% environment variables.
func ExpandHome(path string) string {
	return ExpandEnvAndHome(path)
}

func expandPercentEnvVars(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '%' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := strings.IndexByte(s[i+1:], '%')
		if end < 0 {
			b.WriteString(s[i:])
			break
		}
		name := s[i+1 : i+1+end]
		if name == "" || strings.ContainsAny(name, `/\ `+"\t\r\n") {
			b.WriteByte('%')
			i++
			continue
		}
		if val := os.Getenv(name); val != "" {
			b.WriteString(val)
		} else {
			b.WriteString(s[i : i+end+2])
		}
		i += end + 2
	}
	return b.String()
}

func hasWindowsDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ResolveBin resolves the first existing or PATH-discoverable binary from
// candidates. Paths containing path separators or volume prefixes are checked
// on disk (after home and environment expansion); bare binary names are
// resolved via exec.LookPath.
func ResolveBin(candidates []string) (string, bool) {
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		expanded := ExpandHome(candidate)
		if strings.ContainsAny(expanded, `/\`) || filepath.VolumeName(expanded) != "" || hasWindowsDrivePrefix(expanded) {
			if info, err := os.Stat(expanded); err == nil && !info.IsDir() {
				return expanded, true
			}
			// On POSIX hosts, allow Windows-style backslashes (e.g. from %LOCALAPPDATA%\...
			// in cross-platform tests) to resolve when normalized to forward slashes.
			if os.PathSeparator == '/' && strings.Contains(expanded, `\`) && !hasWindowsDrivePrefix(expanded) && !strings.HasPrefix(expanded, `\\`) {
				alt := strings.ReplaceAll(expanded, `\`, "/")
				if info, err := os.Stat(alt); err == nil && !info.IsDir() {
					return alt, true
				}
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

// ResolveCLIBin resolves the first existing or PATH-discoverable CLI binary
// from candidates.
func ResolveCLIBin(candidates []string) (string, bool) {
	return ResolveBin(candidates)
}

// ResolveAppBin resolves the executable path for an application spec, probing
// AppBinCandidates and falling back to expanded AppBin if no installed binary is found.
func ResolveAppBin(spec AppSpec) string {
	if spec.AppBin != "" && !slices.Contains(spec.AppBinCandidates, spec.AppBin) {
		if resolved, ok := ResolveBin([]string{spec.AppBin}); ok {
			return resolved
		}
	}
	if resolved, ok := ResolveBin(spec.AppBinCandidates); ok {
		return resolved
	}
	if spec.AppBin != "" {
		if resolved, ok := ResolveBin([]string{spec.AppBin}); ok {
			return resolved
		}
		return ExpandHome(spec.AppBin)
	}
	if len(spec.AppBinCandidates) > 0 {
		return ExpandHome(spec.AppBinCandidates[0])
	}
	return ""
}

// IsArtCraftCLI reports whether command refers to a known ArtCraft application
// or CLI binary across supported platforms (from built-in specs, overrides,
// /Applications/*Craft*.app bundles, or Windows Program Files/ArtCraft *Craft*
// paths excluding ArtCraft Launcher).
func IsArtCraftCLI(command string, overrides map[string]AppSpec) bool {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return false
	}

	expanded := ExpandHome(trimmed)
	cmdBase := normalizeBinaryName(expanded)
	if cmdBase == "" || cmdBase == "." || cmdBase == ".." {
		return false
	}
	normalizedCmd := normalizeCrossPlatformPath(expanded)

	for _, specs := range allOSSpecs {
		for _, spec := range specs {
			if matchesAppSpec(normalizedCmd, cmdBase, spec) {
				return true
			}
		}
	}
	for _, spec := range overrides {
		if matchesAppSpec(normalizedCmd, cmdBase, spec) {
			return true
		}
	}

	return isArtCraftInstallPath(expanded)
}

func matchesAppSpec(normalizedCmd, cmdBase string, spec AppSpec) bool {
	if matchesBinaryRef(normalizedCmd, cmdBase, spec.AppBin) {
		return true
	}
	for _, cand := range spec.AppBinCandidates {
		if matchesBinaryRef(normalizedCmd, cmdBase, cand) {
			return true
		}
	}
	for _, cand := range spec.CLIBinCandidates {
		if matchesBinaryRef(normalizedCmd, cmdBase, cand) {
			return true
		}
	}
	return false
}

func matchesBinaryRef(normalizedCmd, cmdBase, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}
	expandedRef := ExpandHome(ref)
	normalizedRef := normalizeCrossPlatformPath(expandedRef)
	if strings.EqualFold(normalizedCmd, normalizedRef) {
		return true
	}
	refBase := normalizeBinaryName(expandedRef)
	return refBase != "" && cmdBase == refBase
}

func normalizeCrossPlatformPath(p string) string {
	slashed := strings.ReplaceAll(p, `\`, "/")
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(slashed)))
}

func crossPlatformBase(p string) string {
	if p == "" || strings.HasSuffix(p, "/") || strings.HasSuffix(p, `\`) {
		return ""
	}
	if idx := strings.LastIndexAny(p, `/\`); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func normalizeBinaryName(path string) string {
	base := strings.ToLower(crossPlatformBase(path))
	return strings.TrimSuffix(base, ".exe")
}

func isArtCraftInstallPath(expanded string) bool {
	slashed := strings.ToLower(strings.ReplaceAll(expanded, `\`, "/"))
	if isArtCraftAppBundleCommand(slashed) {
		return true
	}
	return isArtCraftWindowsPath(slashed)
}

func isArtCraftAppBundleCommand(slashed string) bool {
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

func isArtCraftWindowsPath(slashed string) bool {
	rawSegs := strings.Split(slashed, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, s := range rawSegs {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) < 3 {
		return false
	}
	if slices.Contains(segs, "artcraft launcher") || slices.Contains(segs, "artcraft launcher.app") {
		return false
	}
	for i := 0; i < len(segs); i++ {
		switch segs[i] {
		case "program files", "program files (x86)", "%programfiles%", "%programfiles(x86)%":
			if i+2 >= len(segs) {
				continue
			}
			appDir := segs[i+1]
			if appDir == "artcraft" {
				if i+3 < len(segs) {
					subDir := segs[i+2]
					if subDir != "launcher" && strings.Contains(subDir, "craft") {
						return true
					}
				}
				continue
			}
			if strings.Contains(appDir, "craft") {
				return true
			}
		case "artcraft":
			if i+2 >= len(segs) {
				continue
			}
			appDir := segs[i+1]
			if appDir != "launcher" && strings.Contains(appDir, "craft") {
				return true
			}
		}
	}
	return false
}
