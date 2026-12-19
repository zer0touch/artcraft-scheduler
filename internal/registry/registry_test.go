package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestBuiltinAppsPresentAndValid(t *testing.T) {
	expected := []string{
		"anicraft",
		"cadcraft",
		"craft-anything",
		"deckcraft",
		"designcraft",
		"effectcraft",
		"figcraft",
		"filmcraft",
		"solidcraft",
		"soundcraft",
		"vectorcraft",
	}

	b := Builtin()
	if len(b) != len(expected) {
		t.Fatalf("expected %d builtin apps, got %d", len(expected), len(b))
	}

	for _, name := range expected {
		spec, ok := b[name]
		if !ok {
			t.Errorf("missing builtin app %q", name)
			continue
		}
		if spec.Name != name {
			t.Errorf("builtin %q has Name=%q", name, spec.Name)
		}
		if spec.AppBin == "" {
			t.Errorf("builtin %q has empty AppBin", name)
		}
	}

	// Verify key app-specific behaviors from verified ArtCraft specs.
	tests := []struct {
		name              string
		supportsControl   bool
		supportsAllowPath bool
		controlPortEnv    string
		tokenEnv          string
		mcpArgs           []string
		appReadRoot       string
		appWriteRoot      string
		mcpReadRoot       string
		mcpWriteRoot      string
		wantNotes         bool
	}{
		{
			name:              "solidcraft",
			supportsControl:   true,
			supportsAllowPath: true,
			mcpArgs:           []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		},
		{
			name:            "deckcraft",
			supportsControl: true,
			controlPortEnv:  "DECKCRAFT_CONTROL_PORT",
			mcpArgs:         []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		},
		{
			name:            "designcraft",
			supportsControl: true,
			controlPortEnv:  "DESIGNCRAFT_CONTROL_PORT",
			mcpArgs:         []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
		},
		{
			name:            "effectcraft",
			supportsControl: true,
			controlPortEnv:  "EFFECTCRAFT_CONTROL_PORT",
			mcpArgs:         []string{"mcp", "--bridge", "127.0.0.1:{{port}}"},
			mcpReadRoot:     "--automation-read-root",
			mcpWriteRoot:    "--automation-write-root",
		},
		{
			name:            "figcraft",
			supportsControl: true,
			mcpArgs:         []string{"mcp", "--attach", "127.0.0.1:{{port}}"},
			appReadRoot:     "--automation-read-root",
			appWriteRoot:    "--automation-write-root",
		},
		{
			name:            "filmcraft",
			supportsControl: true,
			controlPortEnv:  "FILMCRAFT_CONTROL_PORT",
			tokenEnv:        "FILMCRAFT_CONTROL_TOKEN",
			mcpArgs:         []string{"--bridge", "127.0.0.1:{{port}}", "mcp"},
		},
		{
			name:            "vectorcraft",
			supportsControl: true,
			controlPortEnv:  "VECTORCRAFT_CONTROL_PORT",
			mcpArgs:         []string{"mcp", "--connect", "127.0.0.1:{{port}}"},
			appReadRoot:     "--automation-read-root",
			appWriteRoot:    "--automation-write-root",
		},
		{
			name:            "cadcraft",
			supportsControl: true,
			controlPortEnv:  "CADCRAFT_CONTROL_PORT",
			wantNotes:       true,
		},
		{
			name:            "soundcraft",
			supportsControl: true,
			controlPortEnv:  "SOUNDCRAFT_CONTROL_PORT",
			wantNotes:       true,
		},
		{
			name:            "anicraft",
			supportsControl: false,
			mcpArgs:         []string{"mcp"},
		},
		{
			name:            "craft-anything",
			supportsControl: false,
			mcpArgs:         []string{"mcp"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := b[tc.name]
			if !ok {
				t.Fatalf("missing %q", tc.name)
			}
			if spec.SupportsControl != tc.supportsControl {
				t.Errorf("SupportsControl = %v, want %v", spec.SupportsControl, tc.supportsControl)
			}
			if spec.SupportsAllowPath != tc.supportsAllowPath {
				t.Errorf("SupportsAllowPath = %v, want %v", spec.SupportsAllowPath, tc.supportsAllowPath)
			}
			if spec.ControlPortEnv != tc.controlPortEnv {
				t.Errorf("ControlPortEnv = %q, want %q", spec.ControlPortEnv, tc.controlPortEnv)
			}
			if spec.TokenEnv != tc.tokenEnv {
				t.Errorf("TokenEnv = %q, want %q", spec.TokenEnv, tc.tokenEnv)
			}
			if !reflect.DeepEqual(spec.MCPArgs, tc.mcpArgs) {
				t.Errorf("MCPArgs = %v, want %v", spec.MCPArgs, tc.mcpArgs)
			}
			if spec.AppReadRootFlag != tc.appReadRoot {
				t.Errorf("AppReadRootFlag = %q, want %q", spec.AppReadRootFlag, tc.appReadRoot)
			}
			if spec.AppWriteRootFlag != tc.appWriteRoot {
				t.Errorf("AppWriteRootFlag = %q, want %q", spec.AppWriteRootFlag, tc.appWriteRoot)
			}
			if spec.MCPReadRootFlag != tc.mcpReadRoot {
				t.Errorf("MCPReadRootFlag = %q, want %q", spec.MCPReadRootFlag, tc.mcpReadRoot)
			}
			if spec.MCPWriteRootFlag != tc.mcpWriteRoot {
				t.Errorf("MCPWriteRootFlag = %q, want %q", spec.MCPWriteRootFlag, tc.mcpWriteRoot)
			}
			if tc.wantNotes && spec.Notes == "" {
				t.Errorf("expected non-empty Notes for %q", tc.name)
			}
			if tc.supportsControl {
				wantControl := []string{"--control", "{{port}}"}
				if !reflect.DeepEqual(spec.ControlArgs, wantControl) {
					t.Errorf("ControlArgs = %v, want %v", spec.ControlArgs, wantControl)
				}
			} else if len(spec.ControlArgs) != 0 {
				t.Errorf("expected empty ControlArgs when SupportsControl=false, got %v", spec.ControlArgs)
			}
		})
	}
}

func TestBuiltinDeepCopy(t *testing.T) {
	first := Builtin()
	solid := first["solidcraft"]
	solid.AppBin = "/mutated"
	solid.CLIBinCandidates[0] = "/mutated-cli"
	solid.ControlArgs[0] = "--mutated"
	solid.MCPArgs[0] = "mutated"
	first["solidcraft"] = solid
	delete(first, "deckcraft")

	second := Builtin()
	if _, ok := second["deckcraft"]; !ok {
		t.Fatal("deleting from Builtin() return map mutated registry")
	}
	if second["solidcraft"].AppBin != "/Applications/SolidCraft.app/Contents/MacOS/SolidCraft" {
		t.Errorf("AppBin mutated: %q", second["solidcraft"].AppBin)
	}
	if second["solidcraft"].CLIBinCandidates[0] != "/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli" {
		t.Errorf("CLIBinCandidates mutated: %v", second["solidcraft"].CLIBinCandidates)
	}
	if second["solidcraft"].ControlArgs[0] != "--control" {
		t.Errorf("ControlArgs mutated: %v", second["solidcraft"].ControlArgs)
	}
	if second["solidcraft"].MCPArgs[0] != "mcp" {
		t.Errorf("MCPArgs mutated: %v", second["solidcraft"].MCPArgs)
	}
}

func TestListSortedAndIsolated(t *testing.T) {
	items := List()
	if len(items) != 11 {
		t.Fatalf("expected 11 items, got %d", len(items))
	}

	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
	}
	if !slices.IsSorted(names) {
		t.Fatalf("List() not sorted by Name: %v", names)
	}

	// Mutate slice in returned item and ensure List() stays untouched.
	items[0].CLIBinCandidates[0] = "/tmp/broken"
	again := List()
	if again[0].CLIBinCandidates[0] == "/tmp/broken" {
		t.Fatal("mutating List() item affected subsequent List() calls")
	}
}

func TestLookup(t *testing.T) {
	t.Run("case insensitive builtin", func(t *testing.T) {
		spec, ok := Lookup("  SolidCraft  ", nil)
		if !ok {
			t.Fatal("expected solidcraft to be found")
		}
		if spec.Name != "solidcraft" || !spec.SupportsAllowPath || !spec.SupportsControl {
			t.Errorf("unexpected spec: %+v", spec)
		}
	})

	t.Run("unknown and empty", func(t *testing.T) {
		if _, ok := Lookup("", nil); ok {
			t.Error("expected empty name lookup to return false")
		}
		if _, ok := Lookup("   ", nil); ok {
			t.Error("expected whitespace name lookup to return false")
		}
		if _, ok := Lookup("not-an-app", nil); ok {
			t.Error("expected unknown app lookup to return false")
		}
	})

	t.Run("merge override onto builtin", func(t *testing.T) {
		overrides := map[string]AppSpec{
			"SolidCraft": {
				AppBin:           "/custom/SolidCraft",
				CLIBinCandidates: []string{"/custom/solidcraft-cli"},
				TokenEnv:         "CUSTOM_TOKEN",
				Notes:            "custom note",
			},
		}
		spec, ok := Lookup("solidcraft", overrides)
		if !ok {
			t.Fatal("expected lookup to succeed")
		}
		if spec.Name != "solidcraft" {
			t.Errorf("Name = %q, want solidcraft", spec.Name)
		}
		if spec.AppBin != "/custom/SolidCraft" {
			t.Errorf("AppBin = %q, want /custom/SolidCraft", spec.AppBin)
		}
		if !reflect.DeepEqual(spec.CLIBinCandidates, []string{"/custom/solidcraft-cli"}) {
			t.Errorf("CLIBinCandidates = %v", spec.CLIBinCandidates)
		}
		if spec.TokenEnv != "CUSTOM_TOKEN" {
			t.Errorf("TokenEnv = %q", spec.TokenEnv)
		}
		if spec.Notes != "custom note" {
			t.Errorf("Notes = %q", spec.Notes)
		}
		// Unspecified builtin fields should be preserved.
		if !spec.SupportsControl || !spec.SupportsAllowPath {
			t.Errorf("expected SupportsControl and SupportsAllowPath preserved, got %+v", spec)
		}
		if !reflect.DeepEqual(spec.ControlArgs, []string{"--control", "{{port}}"}) {
			t.Errorf("expected ControlArgs preserved, got %v", spec.ControlArgs)
		}
		if !reflect.DeepEqual(spec.MCPArgs, []string{"mcp", "--connect", "127.0.0.1:{{port}}"}) {
			t.Errorf("expected MCPArgs preserved, got %v", spec.MCPArgs)
		}
	})

	t.Run("override with explicit empty slice clears builtin slice", func(t *testing.T) {
		overrides := map[string]AppSpec{
			"anicraft": {
				MCPArgs:         []string{},
				SupportsControl: true,
				ControlArgs:     []string{"--port", "{{port}}"},
			},
		}
		spec, ok := Lookup("anicraft", overrides)
		if !ok {
			t.Fatal("expected lookup to succeed")
		}
		if spec.MCPArgs == nil || len(spec.MCPArgs) != 0 {
			t.Errorf("expected empty non-nil MCPArgs, got %#v", spec.MCPArgs)
		}
		if !spec.SupportsControl {
			t.Errorf("expected SupportsControl=true from override")
		}
		if !reflect.DeepEqual(spec.ControlArgs, []string{"--port", "{{port}}"}) {
			t.Errorf("ControlArgs = %v", spec.ControlArgs)
		}
	})

	t.Run("custom override app", func(t *testing.T) {
		overrides := map[string]AppSpec{
			"MyCraft": {
				DisplayName:     "MyCraft",
				AppBin:          "/Applications/MyCraft.app/Contents/MacOS/MyCraft",
				MCPArgs:         []string{"mcp", "--port", "{{port}}"},
				SupportsControl: true,
			},
		}
		spec, ok := Lookup("mycraft", overrides)
		if !ok {
			t.Fatal("expected custom override to be found")
		}
		if spec.Name != "mycraft" {
			t.Errorf("Name = %q, want mycraft", spec.Name)
		}
		if spec.AppBin != "/Applications/MyCraft.app/Contents/MacOS/MyCraft" {
			t.Errorf("AppBin = %q", spec.AppBin)
		}
		// Ensure mutating returned slice does not mutate overrides map.
		spec.MCPArgs[0] = "broken"
		if overrides["MyCraft"].MCPArgs[0] != "mcp" {
			t.Fatal("Lookup mutated caller's overrides slice")
		}
	})
}

func TestExpandHome(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	tests := []struct {
		in   string
		want string
	}{
		{in: "~", want: fakeHome},
		{in: "~/.local/bin/cli", want: filepath.Join(fakeHome, ".local/bin/cli")},
		{in: "~other/bin/cli", want: "~other/bin/cli"},
		{in: "/usr/local/bin/cli", want: "/usr/local/bin/cli"},
		{in: "bare-cli", want: "bare-cli"},
		{in: "", want: ""},
	}

	for _, tc := range tests {
		if got := ExpandHome(tc.in); got != tc.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveCLIBin(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	// Create a directory that should NOT be matched as a CLI binary.
	dirCandidate := filepath.Join(tmpDir, "some-dir")
	if err := os.MkdirAll(dirCandidate, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a ~/... binary candidate.
	homeBinRel := ".local/deckcraft/deckcraft-cli"
	homeBinAbs := filepath.Join(tmpDir, homeBinRel)
	if err := os.MkdirAll(filepath.Dir(homeBinAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeBinAbs, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a bare binary candidate in PATH.
	pathDir := filepath.Join(tmpDir, "path-bin")
	if err := os.MkdirAll(pathDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bareBin := filepath.Join(pathDir, "custom-craft-cli")
	if err := os.WriteFile(bareBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir)

	t.Run("skips missing and dir, resolves tilde path", func(t *testing.T) {
		got, ok := ResolveCLIBin([]string{
			"",
			filepath.Join(tmpDir, "nonexistent-cli"),
			dirCandidate,
			"~/" + homeBinRel,
			"custom-craft-cli",
		})
		if !ok {
			t.Fatal("expected ResolveCLIBin to succeed")
		}
		if got != homeBinAbs {
			t.Errorf("got %q, want %q", got, homeBinAbs)
		}
	})

	t.Run("resolves bare name via PATH", func(t *testing.T) {
		got, ok := ResolveCLIBin([]string{
			"~/.local/missing/cli",
			"custom-craft-cli",
		})
		if !ok {
			t.Fatal("expected ResolveCLIBin to find bare name in PATH")
		}
		if got != bareBin {
			t.Errorf("got %q, want %q", got, bareBin)
		}
	})

	t.Run("returns false when nothing matches", func(t *testing.T) {
		if got, ok := ResolveCLIBin([]string{"/no/such/binary", "no-such-bare-cli"}); ok || got != "" {
			t.Errorf("expected (\"\", false), got (%q, %v)", got, ok)
		}
		if got, ok := ResolveCLIBin(nil); ok || got != "" {
			t.Errorf("expected (\"\", false) for nil, got (%q, %v)", got, ok)
		}
	})
}

func TestAppSpecYAMLAndJSONRoundTrip(t *testing.T) {
	orig, ok := Lookup("filmcraft", nil)
	if !ok {
		t.Fatal("expected filmcraft in builtin registry")
	}

	yamlBytes, err := yaml.Marshal(orig)
	if err != nil {
		t.Fatalf("yaml.Marshal failed: %v", err)
	}
	var fromYAML AppSpec
	if err := yaml.Unmarshal(yamlBytes, &fromYAML); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	if !reflect.DeepEqual(fromYAML, orig) {
		t.Errorf("YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", fromYAML, orig)
	}

	jsonBytes, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var fromJSON AppSpec
	if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if !reflect.DeepEqual(fromJSON, orig) {
		t.Errorf("JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", fromJSON, orig)
	}
}


func TestIsArtCraftCLI(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	positives := []string{
		"/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli",
		"/Applications/SolidCraft.app/Contents/MacOS/SolidCraft",
		"/usr/local/bin/solidcraft-cli",
		"solidcraft-cli",
		"SOLIDCRAFT-CLI.EXE",
		"~/.local/deckcraft/deckcraft-cli",
		filepath.Join(fakeHome, ".local/deckcraft/deckcraft-cli"),
		"deckcraft-cli",
		"designcraft-cli",
		"~/.local/effectcraft/effectcraft-cli",
		"effectcraft-cli",
		"~/.local/figcraft/figcraft-cli",
		"figcraft-cli",
		"~/.local/filmcraft/filmcraft-cli",
		"filmcraft-cli",
		"~/.local/vectorcraft/vectorcraft-cli",
		"vectorcraft-cli",
		"cadcraft-cli",
		"soundcraft-cli",
		"/Applications/AniCraft.app/Contents/MacOS/anicraft-cli",
		"anicraft-cli",
		"/Applications/Craft Anything.app/Contents/MacOS/craft-anything-cli",
		"craft-anything-cli",
		"/Applications/FutureCraft.app/Contents/MacOS/futurecraft-cli",
		"/Applications/craft-studio.app/Contents/MacOS/helper",
	}

	for _, cmd := range positives {
		if !IsArtCraftCLI(cmd, nil) {
			t.Errorf("IsArtCraftCLI(%q, nil) = false, want true", cmd)
		}
	}

	negatives := []string{
		"",
		"   ",
		"npx",
		"uvx",
		"node",
		"python",
		"python3",
		"docker",
		"/usr/local/bin/github-mcp",
		"github-mcp-server",
		"nota",
		"orcaslicer",
		"/Applications/Nota.app/Contents/MacOS/Nota",
		"/Applications/OrcaSlicer.app/Contents/MacOS/OrcaSlicer",
		"/Applications/ArtCraft Launcher.app/Contents/MacOS/ArtCraft Launcher",
		"/Applications/ArtCraft Launcher.app/Contents/MacOS/artcraft-cli",
		"/Applications/SolidCraft.app/Contents/MacOS/",
		"/Applications/Craft/Nested.app/Contents/MacOS/helper",
	}

	for _, cmd := range negatives {
		if IsArtCraftCLI(cmd, nil) {
			t.Errorf("IsArtCraftCLI(%q, nil) = true, want false", cmd)
		}
	}

	overrides := map[string]AppSpec{
		"custom-studio": {
			Name:             "custom-studio",
			AppBin:           "/opt/custom-studio/CustomStudio",
			CLIBinCandidates: []string{"~/.local/bin/custom-studio-mcp"},
		},
	}

	overridePositives := []string{
		"/opt/custom-studio/CustomStudio",
		"CustomStudio",
		"~/.local/bin/custom-studio-mcp",
		filepath.Join(fakeHome, ".local/bin/custom-studio-mcp"),
		"custom-studio-mcp",
		"solidcraft-cli",
	}
	for _, cmd := range overridePositives {
		if !IsArtCraftCLI(cmd, overrides) {
			t.Errorf("IsArtCraftCLI(%q, overrides) = false, want true", cmd)
		}
	}

	if IsArtCraftCLI("npx", overrides) {
		t.Error("IsArtCraftCLI(\"npx\", overrides) = true, want false")
	}
}
