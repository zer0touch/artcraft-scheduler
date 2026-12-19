package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"artcraft-scheduler/internal/mcpconfig"
	"artcraft-scheduler/internal/ports"
	"artcraft-scheduler/internal/registry"
)

const (
	defaultMCPConfigRel = ".agents/mcp_config.json"
	defaultStateFileRel = ".agents/artcraft-state.json"
	defaultTimeout      = 15 * time.Second
)

// Duration wraps time.Duration with YAML support for duration strings ("15s",
// "500ms") as well as integer seconds (15).
type Duration struct {
	time.Duration
}

// UnmarshalYAML decodes a duration from a YAML scalar string or integer seconds.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	for value != nil && value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	if value == nil {
		return nil
	}
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("invalid duration YAML node kind %v: expected string or integer", value.Kind)
	}
	if value.Tag == "!!null" {
		return nil
	}

	if value.Tag == "!!int" {
		var secs int64
		if err := value.Decode(&secs); err != nil {
			return fmt.Errorf("decode duration seconds: %w", err)
		}
		if secs < 0 {
			return fmt.Errorf("invalid negative duration %ds", secs)
		}
		d.Duration = time.Duration(secs) * time.Second
		return nil
	}

	var raw string
	if err := value.Decode(&raw); err != nil {
		return fmt.Errorf("decode duration string: %w", err)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("empty duration")
	}

	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if secs < 0 {
			return fmt.Errorf("invalid negative duration %ds", secs)
		}
		d.Duration = time.Duration(secs) * time.Second
		return nil
	}

	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	if parsed < 0 {
		return fmt.Errorf("invalid negative duration %q", raw)
	}
	d.Duration = parsed
	return nil
}

// MarshalYAML encodes the Duration as a Go duration string.
func (d Duration) MarshalYAML() (interface{}, error) {
	return d.Duration.String(), nil
}

// Config represents the raw YAML configuration for artcraft-scheduler.
type Config struct {
	PortRange      ports.Range                 `yaml:"port_range"`
	Workspace      string                      `yaml:"workspace"`
	MCPConfig      string                      `yaml:"mcp_config"`
	StateFile      string                      `yaml:"state_file"`
	LogDir         string                      `yaml:"log_dir"`
	StartupTimeout Duration                    `yaml:"startup_timeout"`
	Agent          string                      `yaml:"agent,omitempty"`
	Agents         AgentTargetsList            `yaml:"agents,omitempty"`
	Registry       map[string]registry.AppSpec `yaml:"registry"`
	Apps           AppsList                    `yaml:"apps"`

	configDir    string
	mcpConfigSet bool
}

// AgentTargetConfig defines a single coding-agent MCP configuration target.
type AgentTargetConfig struct {
	Name    string `yaml:"name"`
	Agent   string `yaml:"agent,omitempty"` // defaults to Name
	Enabled *bool  `yaml:"enabled,omitempty"`
	Path    string `yaml:"path,omitempty"`   // optional path override relative to workspace (or ~ / abs)
	Format  string `yaml:"format,omitempty"` // optional format override via mcpconfig.NormalizeFormat
}

// AgentTargetsList decodes an ordered list of coding-agent targets from a YAML
// scalar string, sequence (strings or objects), or mapping (name -> object/empty).
type AgentTargetsList []AgentTargetConfig

// UnmarshalYAML decodes AgentTargetsList while preserving declaration order.
func (a *AgentTargetsList) UnmarshalYAML(value *yaml.Node) error {
	value = derefAlias(value)
	if value == nil {
		return nil
	}
	if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
		*a = nil
		return nil
	}

	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag != "!!str" {
			return fmt.Errorf("agents: expected string, sequence, or mapping, got %s", value.Tag)
		}
		var name string
		if err := value.Decode(&name); err != nil {
			return fmt.Errorf("agents: decode agent name: %w", err)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return errors.New("agents: empty agent name")
		}
		*a = []AgentTargetConfig{{
			Name:  name,
			Agent: name,
		}}
		return nil

	case yaml.SequenceNode:
		out := make([]AgentTargetConfig, 0, len(value.Content))
		for i, elem := range value.Content {
			elem = derefAlias(elem)
			if elem == nil {
				return fmt.Errorf("agents[%d]: unexpected nil node", i)
			}
			switch elem.Kind {
			case yaml.ScalarNode:
				if elem.Tag == "!!null" {
					return fmt.Errorf("agents[%d]: agent name cannot be null", i)
				}
				if elem.Tag != "!!str" {
					return fmt.Errorf("agents[%d]: expected string agent name, got %s", i, elem.Tag)
				}
				var name string
				if err := elem.Decode(&name); err != nil {
					return fmt.Errorf("agents[%d]: decode agent name: %w", i, err)
				}
				name = strings.TrimSpace(name)
				if name == "" {
					return fmt.Errorf("agents[%d]: empty agent name", i)
				}
				out = append(out, AgentTargetConfig{
					Name:  name,
					Agent: name,
				})
			case yaml.MappingNode:
				var target AgentTargetConfig
				if err := elem.Decode(&target); err != nil {
					return fmt.Errorf("agents[%d]: decode agent target: %w", i, err)
				}
				normalizeTargetNames(&target, "")
				if target.Name == "" {
					return fmt.Errorf("agents[%d]: agent target requires name or agent", i)
				}
				out = append(out, target)
			default:
				return fmt.Errorf("agents[%d]: expected string or mapping, got node kind %v", i, elem.Kind)
			}
		}
		*a = out
		return nil

	case yaml.MappingNode:
		if len(value.Content)%2 != 0 {
			return errors.New("agents: malformed YAML mapping")
		}
		out := make([]AgentTargetConfig, 0, len(value.Content)/2)
		for i := 0; i < len(value.Content); i += 2 {
			kNode := derefAlias(value.Content[i])
			vNode := derefAlias(value.Content[i+1])
			if kNode == nil || kNode.Kind != yaml.ScalarNode {
				return fmt.Errorf("agents entry %d: expected scalar target name", i/2)
			}
			var keyName string
			if err := kNode.Decode(&keyName); err != nil {
				return fmt.Errorf("agents entry %d: decode key: %w", i/2, err)
			}
			keyName = strings.TrimSpace(keyName)
			if keyName == "" {
				return fmt.Errorf("agents entry %d: empty target name", i/2)
			}

			var target AgentTargetConfig
			if vNode != nil && !(vNode.Kind == yaml.ScalarNode && vNode.Tag == "!!null") {
				if vNode.Kind != yaml.MappingNode {
					return fmt.Errorf("agents.%s: expected mapping or null, got node kind %v", keyName, vNode.Kind)
				}
				if err := vNode.Decode(&target); err != nil {
					return fmt.Errorf("agents.%s: decode agent target: %w", keyName, err)
				}
			}
			normalizeTargetNames(&target, keyName)
			out = append(out, target)
		}
		*a = out
		return nil

	default:
		return fmt.Errorf("agents: expected string, sequence, or mapping, got node kind %v", value.Kind)
	}
}

// AppInstanceConfig defines a single scheduled ArtCraft application instance.
type AppInstanceConfig struct {
	Name         string            `yaml:"name"`
	App          string            `yaml:"app,omitempty"`
	Type         string            `yaml:"type,omitempty"`
	Enabled      *bool             `yaml:"enabled,omitempty"`
	Port         int               `yaml:"port,omitempty"`
	PortRange    *ports.Range      `yaml:"port_range,omitempty"`
	AppBin       string            `yaml:"app_bin,omitempty"`
	CLIBin       string            `yaml:"cli_bin,omitempty"`
	ControlArgs  []string          `yaml:"control_args,omitempty"`
	MCPArgs      []string          `yaml:"mcp_args,omitempty"`
	ExtraAppArgs []string          `yaml:"extra_app_args,omitempty"`
	ExtraMCPArgs []string          `yaml:"extra_mcp_args,omitempty"`
	AllowPaths   *[]string         `yaml:"allow_paths,omitempty"`
	ReadRoots    []string          `yaml:"read_roots,omitempty"`
	WriteRoots   []string          `yaml:"write_roots,omitempty"`
	Env          map[string]string `yaml:"env,omitempty"`
	Token        string            `yaml:"token,omitempty"`
}

// AppsList decodes an ordered list of app instances from either a YAML
// sequence (strings or objects) or a YAML mapping (name -> object/empty).
type AppsList []AppInstanceConfig

// UnmarshalYAML decodes AppsList while preserving declaration order.
func (a *AppsList) UnmarshalYAML(value *yaml.Node) error {
	for value != nil && value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	if value == nil {
		return nil
	}
	if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
		*a = nil
		return nil
	}

	switch value.Kind {
	case yaml.SequenceNode:
		out := make([]AppInstanceConfig, 0, len(value.Content))
		for i, elem := range value.Content {
			elem = derefAlias(elem)
			if elem == nil {
				return fmt.Errorf("apps[%d]: unexpected nil node", i)
			}
			switch elem.Kind {
			case yaml.ScalarNode:
				if elem.Tag == "!!null" {
					return fmt.Errorf("apps[%d]: app name cannot be null", i)
				}
				var name string
				if err := elem.Decode(&name); err != nil {
					return fmt.Errorf("apps[%d]: decode app name: %w", i, err)
				}
				name = strings.TrimSpace(name)
				if name == "" {
					return fmt.Errorf("apps[%d]: empty app name", i)
				}
				out = append(out, AppInstanceConfig{
					Name: name,
					App:  name,
				})
			case yaml.MappingNode:
				var inst AppInstanceConfig
				if err := elem.Decode(&inst); err != nil {
					return fmt.Errorf("apps[%d]: decode app config: %w", i, err)
				}
				normalizeInstanceNames(&inst, "")
				if inst.Name == "" {
					return fmt.Errorf("apps[%d]: app instance requires name or app", i)
				}
				out = append(out, inst)
			default:
				return fmt.Errorf("apps[%d]: expected string or mapping, got node kind %v", i, elem.Kind)
			}
		}
		*a = out
		return nil

	case yaml.MappingNode:
		if len(value.Content)%2 != 0 {
			return errors.New("apps: malformed YAML mapping")
		}
		out := make([]AppInstanceConfig, 0, len(value.Content)/2)
		for i := 0; i < len(value.Content); i += 2 {
			kNode := derefAlias(value.Content[i])
			vNode := derefAlias(value.Content[i+1])
			if kNode == nil || kNode.Kind != yaml.ScalarNode {
				return fmt.Errorf("apps entry %d: expected scalar instance name", i/2)
			}
			var keyName string
			if err := kNode.Decode(&keyName); err != nil {
				return fmt.Errorf("apps entry %d: decode key: %w", i/2, err)
			}
			keyName = strings.TrimSpace(keyName)
			if keyName == "" {
				return fmt.Errorf("apps entry %d: empty instance name", i/2)
			}

			var inst AppInstanceConfig
			if vNode != nil && !(vNode.Kind == yaml.ScalarNode && vNode.Tag == "!!null") {
				if vNode.Kind != yaml.MappingNode {
					return fmt.Errorf("apps.%s: expected mapping or null, got node kind %v", keyName, vNode.Kind)
				}
				if err := vNode.Decode(&inst); err != nil {
					return fmt.Errorf("apps.%s: decode app config: %w", keyName, err)
				}
			}
			normalizeInstanceNames(&inst, keyName)
			out = append(out, inst)
		}
		*a = out
		return nil

	default:
		return fmt.Errorf("apps: expected sequence or mapping, got node kind %v", value.Kind)
	}
}

func derefAlias(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node
}

func normalizeInstanceNames(inst *AppInstanceConfig, keyName string) {
	inst.Name = strings.TrimSpace(inst.Name)
	inst.App = strings.TrimSpace(inst.App)
	inst.Type = strings.TrimSpace(inst.Type)

	if inst.Name == "" {
		inst.Name = strings.TrimSpace(keyName)
	}
	if inst.App == "" && inst.Type != "" {
		inst.App = inst.Type
	}
	if inst.App == "" {
		inst.App = inst.Name
	}
	if inst.Name == "" {
		inst.Name = inst.App
	}
}

func normalizeTargetNames(t *AgentTargetConfig, keyName string) {
	t.Name = strings.TrimSpace(t.Name)
	t.Agent = strings.TrimSpace(t.Agent)
	t.Path = strings.TrimSpace(t.Path)
	t.Format = strings.TrimSpace(t.Format)

	if t.Name == "" {
		t.Name = strings.TrimSpace(keyName)
	}
	if t.Agent == "" {
		t.Agent = t.Name
	}
	if t.Name == "" {
		t.Name = t.Agent
	}
}

// ResolvedTarget describes a resolved coding-agent MCP configuration target.
type ResolvedTarget struct {
	Name   string
	Agent  string
	Path   string
	Format mcpconfig.Format
}

// ResolvedConfig holds fully validated, path-resolved configuration ready for
// port allocation, app launching, and MCP config generation.
type ResolvedConfig struct {
	Workspace      string
	PortRange      ports.Range
	MCPConfigPath  string
	StateFilePath  string
	LogDir         string
	StartupTimeout time.Duration
	Targets        []ResolvedTarget
	Registry       map[string]registry.AppSpec
	Apps           []ResolvedApp
}

// ResolvedApp describes a single enabled application instance after registry
// lookup, path resolution, and argument assembly.
type ResolvedApp struct {
	Name        string
	App         string
	Spec        registry.AppSpec
	Port        int
	PortRange   ports.Range
	AppBin      string
	CLIBin      string
	AllowPaths  []string
	ReadRoots   []string
	WriteRoots  []string
	ControlArgs []string
	MCPArgs     []string
	Env         map[string]string
	Token       string
}

var configCandidates = []string{
	"artcraft.yaml",
	"artcraft.yml",
	filepath.Join(".agents", "artcraft.yaml"),
	filepath.Join(".agents", "artcraft.yml"),
}

// FindConfigFile searches dir for artcraft.yaml, artcraft.yml,
// .agents/artcraft.yaml, or .agents/artcraft.yml in order.
func FindConfigFile(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	dir = registry.ExpandHome(dir)

	for _, rel := range configCandidates {
		candidate := filepath.Join(dir, rel)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no artcraft config file found in %q: %w", dir, os.ErrNotExist)
}

// Load reads and validates a YAML configuration file, applying default values
// for omitted fields.
func Load(path string) (*Config, error) {
	expanded := registry.ExpandHome(strings.TrimSpace(path))
	if expanded == "" {
		return nil, errors.New("config path is empty")
	}

	absPath, err := filepath.Abs(expanded)
	if err != nil {
		return nil, fmt.Errorf("resolve config path %q: %w", path, err)
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", absPath, err)
	}

	cfg := defaultConfig(filepath.Dir(absPath))
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", absPath, err)
	}

	if err := cfg.PortRange.Validate(); err != nil {
		return nil, fmt.Errorf("config %q port_range: %w", absPath, err)
	}
	if strings.TrimSpace(cfg.Workspace) == "" {
		cfg.Workspace = cfg.configDir
	}
	cfg.mcpConfigSet = strings.TrimSpace(cfg.MCPConfig) != ""
	if !cfg.mcpConfigSet {
		cfg.MCPConfig = defaultMCPConfigRel
	}
	if strings.TrimSpace(cfg.StateFile) == "" {
		cfg.StateFile = defaultStateFileRel
	}
	if strings.TrimSpace(cfg.LogDir) == "" {
		cfg.LogDir = os.TempDir()
	}
	if cfg.StartupTimeout.Duration <= 0 {
		cfg.StartupTimeout = Duration{Duration: defaultTimeout}
	}

	return cfg, nil
}

func defaultConfig(configDir string) *Config {
	return &Config{
		PortRange:      ports.DefaultRange(),
		Workspace:      configDir,
		StateFile:      defaultStateFileRel,
		LogDir:         os.TempDir(),
		StartupTimeout: Duration{Duration: defaultTimeout},
		configDir:      configDir,
	}
}

// ResolveOptions configures runtime overrides for Config.ResolveWithOptions.
type ResolveOptions struct {
	Workspace      string
	PortRange      *ports.Range
	StartupTimeout time.Duration
	Agents         []string // optional CLI override (names/comma-separated)
}

// Resolve applies CLI/runtime overrides, resolves filesystem paths, validates
// enabled instances, and builds final control and MCP argument lists.
func (c *Config) Resolve(workspaceOverride string, portRangeOverride *ports.Range, timeoutOverride time.Duration) (*ResolvedConfig, error) {
	return c.ResolveWithOptions(ResolveOptions{
		Workspace:      workspaceOverride,
		PortRange:      portRangeOverride,
		StartupTimeout: timeoutOverride,
	})
}

// ResolveWithOptions applies CLI/runtime overrides (including target coding agents),
// resolves filesystem paths, validates enabled instances, and builds final control
// and MCP argument lists.
func (c *Config) ResolveWithOptions(opts ResolveOptions) (*ResolvedConfig, error) {
	if c == nil {
		return nil, errors.New("config is nil")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("get working directory: %w", err)
	}

	baseDir := c.configDir
	if baseDir == "" {
		baseDir = cwd
	}

	workspace, err := resolveWorkspace(c.Workspace, opts.Workspace, baseDir, cwd)
	if err != nil {
		return nil, err
	}

	portRange := c.PortRange
	if portRange.Min == 0 && portRange.Max == 0 {
		portRange = ports.DefaultRange()
	}
	if opts.PortRange != nil {
		portRange = *opts.PortRange
	}
	if err := portRange.Validate(); err != nil {
		return nil, fmt.Errorf("invalid port_range: %w", err)
	}

	if opts.StartupTimeout < 0 {
		return nil, fmt.Errorf("invalid negative startup timeout override %v", opts.StartupTimeout)
	}
	timeout := c.StartupTimeout.Duration
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if opts.StartupTimeout > 0 {
		timeout = opts.StartupTimeout
	}

	targets, err := c.resolveTargets(workspace, opts.Agents)
	if err != nil {
		return nil, err
	}

	mcpConfigPath := targets[0].Path
	stateFilePath := resolveRelativePath(c.StateFile, defaultStateFileRel, workspace)
	logDir := resolveRelativePath(c.LogDir, os.TempDir(), workspace)

	seenNames := make(map[string]bool, len(c.Apps))
	resolvedApps := make([]ResolvedApp, 0, len(c.Apps))

	for i, rawInst := range c.Apps {
		inst := rawInst
		normalizeInstanceNames(&inst, "")

		if inst.Enabled != nil && !*inst.Enabled {
			continue
		}
		if inst.Name == "" {
			return nil, fmt.Errorf("apps[%d]: missing instance name", i)
		}
		if seenNames[inst.Name] {
			return nil, fmt.Errorf("duplicate enabled app instance name %q", inst.Name)
		}
		seenNames[inst.Name] = true

		if inst.Port < 0 || inst.Port > 65535 {
			return nil, fmt.Errorf("app %q: invalid port %d (must be 0 or 1..65535)", inst.Name, inst.Port)
		}

		instRange := portRange
		if inst.PortRange != nil {
			if err := inst.PortRange.Validate(); err != nil {
				return nil, fmt.Errorf("app %q port_range: %w", inst.Name, err)
			}
			instRange = *inst.PortRange
		}

		spec, ok := registry.Lookup(inst.App, c.Registry)
		if !ok {
			return nil, fmt.Errorf("app %q: unknown app %q", inst.Name, inst.App)
		}

		var appBin string
		if strings.TrimSpace(inst.AppBin) != "" {
			appBin = registry.ExpandHome(strings.TrimSpace(inst.AppBin))
		} else {
			appBin = registry.ResolveAppBin(spec)
		}

		var cliBin string
		if strings.TrimSpace(inst.CLIBin) != "" {
			cliBin = registry.ExpandHome(strings.TrimSpace(inst.CLIBin))
		} else if found, ok := registry.ResolveCLIBin(spec.CLIBinCandidates); ok {
			cliBin = found
		}

		var allowPaths []string
		if inst.AllowPaths == nil {
			if spec.SupportsAllowPath {
				allowPaths = []string{workspace}
			}
		} else {
			allowPaths = resolvePaths(*inst.AllowPaths, workspace)
		}

		readRoots := resolvePaths(inst.ReadRoots, workspace)
		writeRoots := resolvePaths(inst.WriteRoots, workspace)

		controlArgs := buildControlArgs(spec, inst, readRoots, writeRoots)
		mcpArgs := buildMCPArgs(spec, inst, allowPaths, readRoots, writeRoots)

		var env map[string]string
		if len(inst.Env) > 0 {
			env = maps.Clone(inst.Env)
		}

		resolvedApps = append(resolvedApps, ResolvedApp{
			Name:        inst.Name,
			App:         spec.Name,
			Spec:        spec,
			Port:        inst.Port,
			PortRange:   instRange,
			AppBin:      appBin,
			CLIBin:      cliBin,
			AllowPaths:  allowPaths,
			ReadRoots:   readRoots,
			WriteRoots:  writeRoots,
			ControlArgs: controlArgs,
			MCPArgs:     mcpArgs,
			Env:         env,
			Token:       inst.Token,
		})
	}

	var resolvedRegistry map[string]registry.AppSpec
	if len(c.Registry) > 0 {
		resolvedRegistry = make(map[string]registry.AppSpec, len(c.Registry))
		for k, spec := range c.Registry {
			spec.AppBinCandidates = slices.Clone(spec.AppBinCandidates)
			spec.CLIBinCandidates = slices.Clone(spec.CLIBinCandidates)
			spec.ControlArgs = slices.Clone(spec.ControlArgs)
			spec.MCPArgs = slices.Clone(spec.MCPArgs)
			resolvedRegistry[k] = spec
		}
	}

	return &ResolvedConfig{
		Workspace:      workspace,
		PortRange:      portRange,
		MCPConfigPath:  mcpConfigPath,
		StateFilePath:  stateFilePath,
		LogDir:         logDir,
		StartupTimeout: timeout,
		Targets:        targets,
		Registry:       resolvedRegistry,
		Apps:           resolvedApps,
	}, nil
}

func (c *Config) resolveTargets(workspace string, agentOverrides []string) ([]ResolvedTarget, error) {
	if strings.TrimSpace(c.Agent) != "" && len(c.Agents) > 0 {
		return nil, errors.New("config cannot specify both 'agent' and 'agents'")
	}

	var cliAgents []string
	for _, raw := range agentOverrides {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				cliAgents = append(cliAgents, part)
			}
		}
	}

	var enabledTargets []AgentTargetConfig
	cliOverride := len(cliAgents) > 0
	switch {
	case cliOverride:
		enabledTargets = make([]AgentTargetConfig, 0, len(cliAgents))
		for _, name := range cliAgents {
			enabledTargets = append(enabledTargets, AgentTargetConfig{
				Name:  name,
				Agent: name,
			})
		}
	case len(c.Agents) > 0:
		for _, rawTarget := range c.Agents {
			t := rawTarget
			normalizeTargetNames(&t, "")
			if t.Enabled != nil && !*t.Enabled {
				continue
			}
			enabledTargets = append(enabledTargets, t)
		}
		if len(enabledTargets) == 0 {
			return nil, errors.New("agents: no enabled coding agent targets")
		}
	case strings.TrimSpace(c.Agent) != "":
		name := strings.TrimSpace(c.Agent)
		enabledTargets = []AgentTargetConfig{{
			Name:  name,
			Agent: name,
		}}
	default:
		enabledTargets = []AgentTargetConfig{{
			Name:  mcpconfig.DefaultAgent,
			Agent: mcpconfig.DefaultAgent,
		}}
	}

	hasExplicitMCPConfig := c.mcpConfigSet || (c.configDir == "" && strings.TrimSpace(c.MCPConfig) != "")
	seenNames := make(map[string]bool, len(enabledTargets))
	seenPaths := make(map[string]string, len(enabledTargets))
	resolved := make([]ResolvedTarget, 0, len(enabledTargets))

	for i, t := range enabledTargets {
		if t.Name == "" {
			return nil, fmt.Errorf("agents[%d]: missing target name", i)
		}
		nameKey := strings.ToLower(t.Name)
		if seenNames[nameKey] {
			return nil, fmt.Errorf("duplicate enabled coding agent target %q", t.Name)
		}
		seenNames[nameKey] = true

		agentLookup := t.Agent
		if agentLookup == "" {
			agentLookup = t.Name
		}

		spec, known := mcpconfig.LookupAgent(agentLookup)
		if !known && (t.Path == "" || t.Format == "") {
			return nil, fmt.Errorf("unknown coding agent %q", agentLookup)
		}

		agentName := agentLookup
		if known {
			agentName = spec.Name
		}

		rawPath := t.Path
		if rawPath == "" {
			if hasExplicitMCPConfig && (agentName == mcpconfig.DefaultAgent || (!cliOverride && len(enabledTargets) == 1)) {
				rawPath = c.MCPConfig
			} else {
				rawPath = spec.DefaultPath
			}
		}
		resolvedPath := resolveRelativePath(rawPath, "", workspace)

		if prevName, exists := seenPaths[resolvedPath]; exists {
			return nil, fmt.Errorf("duplicate target path %q for coding agents %q and %q", resolvedPath, prevName, t.Name)
		}
		seenPaths[resolvedPath] = t.Name

		format := spec.Format
		if t.Format != "" {
			parsedFormat, err := mcpconfig.NormalizeFormat(t.Format)
			if err != nil {
				return nil, fmt.Errorf("coding agent %q format: %w", t.Name, err)
			}
			format = parsedFormat
		}

		resolved = append(resolved, ResolvedTarget{
			Name:   t.Name,
			Agent:  agentName,
			Path:   resolvedPath,
			Format: format,
		})
	}

	return resolved, nil
}

func resolveWorkspace(cfgWorkspace, override, configBaseDir, cwd string) (string, error) {
	var raw string
	var relBase string

	if strings.TrimSpace(override) != "" {
		raw = strings.TrimSpace(override)
		relBase = cwd
	} else if strings.TrimSpace(cfgWorkspace) != "" {
		raw = strings.TrimSpace(cfgWorkspace)
		relBase = configBaseDir
	} else {
		raw = configBaseDir
		relBase = cwd
	}

	expanded := registry.ExpandHome(raw)
	if !filepath.IsAbs(expanded) {
		expanded = filepath.Join(relBase, expanded)
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve workspace %q: %w", raw, err)
	}
	return abs, nil
}

func resolveRelativePath(raw, defaultValue, workspace string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		val = defaultValue
	}
	val = registry.ExpandHome(val)
	if filepath.IsAbs(val) {
		return filepath.Clean(val)
	}
	return filepath.Clean(filepath.Join(workspace, val))
}

func resolvePaths(paths []string, workspace string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = registry.ExpandHome(p)
		if !filepath.IsAbs(p) {
			p = filepath.Clean(filepath.Join(workspace, p))
		} else {
			p = filepath.Clean(p)
		}
		out = append(out, p)
	}
	return out
}

func buildControlArgs(spec registry.AppSpec, inst AppInstanceConfig, readRoots, writeRoots []string) []string {
	var args []string
	if inst.ControlArgs != nil {
		args = slices.Clone(inst.ControlArgs)
	} else {
		args = slices.Clone(spec.ControlArgs)
	}

	if spec.AppReadRootFlag != "" {
		for _, root := range readRoots {
			args = append(args, spec.AppReadRootFlag, root)
		}
	}
	if spec.AppWriteRootFlag != "" {
		for _, root := range writeRoots {
			args = append(args, spec.AppWriteRootFlag, root)
		}
	}
	args = append(args, inst.ExtraAppArgs...)
	return args
}

func buildMCPArgs(spec registry.AppSpec, inst AppInstanceConfig, allowPaths, readRoots, writeRoots []string) []string {
	var args []string
	if inst.MCPArgs != nil {
		args = slices.Clone(inst.MCPArgs)
	} else {
		args = slices.Clone(spec.MCPArgs)
	}

	if spec.SupportsAllowPath {
		for _, p := range allowPaths {
			args = append(args, "--allow-path", p)
		}
	}
	if spec.MCPReadRootFlag != "" {
		for _, root := range readRoots {
			args = append(args, spec.MCPReadRootFlag, root)
		}
	}
	if spec.MCPWriteRootFlag != "" {
		for _, root := range writeRoots {
			args = append(args, spec.MCPWriteRootFlag, root)
		}
	}
	args = append(args, inst.ExtraMCPArgs...)
	return args
}
