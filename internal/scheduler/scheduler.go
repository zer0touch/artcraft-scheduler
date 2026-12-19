package scheduler

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"artcraft-scheduler/internal/config"
	"artcraft-scheduler/internal/launcher"
	"artcraft-scheduler/internal/mcpconfig"
	"artcraft-scheduler/internal/ports"
	"artcraft-scheduler/internal/registry"
)

// Options configures scheduler operations across up, status, stop, and apps.
type Options struct {
	ConfigPath     string
	Workspace      string
	PortRange      string
	StartupTimeout time.Duration
	Agents         []string
	DryRun         bool
	Restart        bool
	JSON           bool
	Out            io.Writer
	Err            io.Writer
}

// InitOptions configures starter artcraft.yaml generation.
type InitOptions struct {
	Workspace string
	OutPath   string
	AppsCSV   string
	PortRange string
	AgentsCSV string
	Force     bool
}

// TargetUpResult summarizes a single coding-agent MCP target written or previewed by Up.
type TargetUpResult struct {
	Name           string           `json:"name"`
	Agent          string           `json:"agent"`
	Path           string           `json:"path"`
	Format         mcpconfig.Format `json:"format"`
	RenderedConfig string           `json:"rendered_config,omitempty"`
}

// InstanceUpResult summarizes a single scheduled application instance after Up.
type InstanceUpResult struct {
	Name            string   `json:"name"`
	App             string   `json:"app"`
	Port            int      `json:"port,omitempty"`
	PID             int      `json:"pid,omitempty"`
	LogFile         string   `json:"log_file,omitempty"`
	AppBin          string   `json:"app_bin"`
	CLIBin          string   `json:"cli_bin,omitempty"`
	ControlArgs     []string `json:"control_args,omitempty"`
	MCPArgs         []string `json:"mcp_args,omitempty"`
	SupportsControl bool     `json:"supports_control"`
	Reused          bool     `json:"reused"`
	MCPConfigured   bool     `json:"mcp_configured"`
}

// UpResult summarizes the outcome of Up.
type UpResult struct {
	Workspace         string             `json:"workspace"`
	ConfigPath        string             `json:"config_path"`
	MCPConfigPath     string             `json:"mcp_config_path"`
	StateFilePath     string             `json:"state_file_path"`
	DryRun            bool               `json:"dry_run"`
	Targets           []TargetUpResult   `json:"targets,omitempty"`
	Instances         []InstanceUpResult `json:"instances"`
	Warnings          []string           `json:"warnings,omitempty"`
	RenderedMCPConfig string             `json:"rendered_mcp_config,omitempty"`
}

// InstanceStatus represents runtime health of a tracked instance.
type InstanceStatus struct {
	Name            string `json:"name"`
	App             string `json:"app"`
	Port            int    `json:"port,omitempty"`
	PID             int    `json:"pid,omitempty"`
	Alive           bool   `json:"alive"`
	Listening       bool   `json:"listening"`
	SupportsControl bool   `json:"supports_control"`
	LogFile         string `json:"log_file,omitempty"`
	StartedAt       string `json:"started_at,omitempty"`
}

// StatusResult summarizes tracked instances in the workspace state file.
type StatusResult struct {
	Workspace      string              `json:"workspace"`
	StateFilePath  string              `json:"state_file_path"`
	UpdatedAt      string              `json:"updated_at,omitempty"`
	ManagedServers []string            `json:"managed_servers,omitempty"`
	ManagedTargets map[string][]string `json:"managed_targets,omitempty"`
	Instances      []InstanceStatus    `json:"instances"`
}

// StoppedInstance summarizes a single instance handled by Stop.
type StoppedInstance struct {
	Name     string `json:"name"`
	App      string `json:"app"`
	Port     int    `json:"port,omitempty"`
	PID      int    `json:"pid,omitempty"`
	WasAlive bool   `json:"was_alive"`
	Stopped  bool   `json:"stopped"`
}

// StopResult summarizes the outcome of Stop.
type StopResult struct {
	Workspace     string            `json:"workspace"`
	StateFilePath string            `json:"state_file_path"`
	Stopped       []StoppedInstance `json:"stopped"`
}

// AppStatusInfo describes a registered ArtCraft application and local binary availability.
type AppStatusInfo struct {
	Name              string   `json:"name"`
	DisplayName       string   `json:"display_name,omitempty"`
	AppBin            string   `json:"app_bin"`
	AppInstalled      bool     `json:"app_installed"`
	CLIBin            string   `json:"cli_bin,omitempty"`
	CLIInstalled      bool     `json:"cli_installed"`
	SupportsControl   bool     `json:"supports_control"`
	SupportsAllowPath bool     `json:"supports_allow_path,omitempty"`
	ControlPortEnv    string   `json:"control_port_env,omitempty"`
	TokenEnv          string   `json:"token_env,omitempty"`
	MCPArgs           []string `json:"mcp_args,omitempty"`
	Notes             string   `json:"notes,omitempty"`
}

// Service orchestrates ArtCraft app scheduling, port allocation, and MCP config generation.
type Service struct {
	Allocator *ports.Allocator
}

// NewService constructs a Service with the provided port allocator (or default).
func NewService(alloc *ports.Allocator) *Service {
	if alloc == nil {
		alloc = ports.NewAllocator()
	}
	return &Service{Allocator: alloc}
}

// Up allocates free control ports, launches missing/restarted ArtCraft apps,
// and updates .agents/mcp_config.json and .agents/artcraft-state.json.
func Up(ctx context.Context, opts Options) (*UpResult, error) {
	return NewService(nil).Up(ctx, opts)
}

// Status checks the liveness and control-port readiness of tracked instances.
func Status(opts Options) (*StatusResult, error) {
	return NewService(nil).Status(opts)
}

// Stop terminates matching (or all) running instances and updates state.
func Stop(opts Options, targets []string) (*StopResult, error) {
	return NewService(nil).Stop(opts, targets)
}

// Init writes a starter artcraft.yaml configuration file.
func Init(workspace, outPath, appsCSV, portRange string, force bool) (string, error) {
	return NewService(nil).Init(workspace, outPath, appsCSV, portRange, force)
}

// InitWithOptions writes a starter artcraft.yaml configuration file with full options.
func InitWithOptions(opts InitOptions) (string, error) {
	return NewService(nil).InitWithOptions(opts)
}

// ListApps returns built-in and custom registry apps along with binary availability.
func ListApps(opts Options) ([]AppStatusInfo, error) {
	return NewService(nil).ListApps(opts)
}

// ListAgents returns all built-in coding agent specs supported for MCP config output.
func ListAgents() []mcpconfig.AgentSpec {
	return NewService(nil).ListAgents()
}

// Up allocates free control ports, launches missing/restarted ArtCraft apps,
// and updates .agents/mcp_config.json and .agents/artcraft-state.json.
func (s *Service) Up(ctx context.Context, opts Options) (*UpResult, error) {
	if s.Allocator == nil {
		s.Allocator = ports.NewAllocator()
	}

	cfgPath, err := resolveConfigPath(opts.ConfigPath, opts.Workspace)
	if err != nil {
		return nil, err
	}

	var portRangeOverride *ports.Range
	if strings.TrimSpace(opts.PortRange) != "" {
		pr, err := ports.ParseRange(opts.PortRange)
		if err != nil {
			return nil, fmt.Errorf("invalid port-range %q: %w", opts.PortRange, err)
		}
		portRangeOverride = &pr
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	resolved, err := cfg.ResolveWithOptions(config.ResolveOptions{
		Workspace:      opts.Workspace,
		PortRange:      portRangeOverride,
		StartupTimeout: opts.StartupTimeout,
		Agents:         opts.Agents,
	})
	if err != nil {
		return nil, err
	}

	existingState, err := launcher.LoadState(resolved.StateFilePath)
	if err != nil {
		return nil, err
	}

	newState := &launcher.StateFile{
		Workspace:      resolved.Workspace,
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
		ManagedTargets: cloneManagedTargets(existingState.ManagedTargets),
		Instances:      make(map[string]launcher.InstanceState, len(resolved.Apps)),
	}

	// Pre-determine which instances will be reused so their ports are reserved in
	// usedPorts before allocating ports for new instances.
	reusedStates := make(map[string]launcher.InstanceState, len(resolved.Apps))
	usedPorts := make(map[int]bool, len(resolved.Apps))
	fixedPortsByOther := make(map[int]string, len(resolved.Apps))

	for _, inst := range resolved.Apps {
		if prev, ok := existingState.Instances[inst.Name]; ok && !opts.Restart {
			alive, listening := launcher.CheckInstance(prev)
			portMatches := inst.Port == 0 || prev.Port == inst.Port
			if alive && (!inst.Spec.SupportsControl || listening) && portMatches {
				reusedStates[inst.Name] = prev
				if prev.Port > 0 {
					usedPorts[prev.Port] = true
				}
				continue
			}
		}
		if inst.Spec.SupportsControl && inst.Port > 0 {
			if _, exists := fixedPortsByOther[inst.Port]; !exists {
				fixedPortsByOther[inst.Port] = inst.Name
			}
		}
	}

	managedServers := make(map[string]mcpconfig.ServerConfig, len(resolved.Apps))
	results := make([]InstanceUpResult, 0, len(resolved.Apps))
	var warnings []string

	for _, inst := range resolved.Apps {
		var (
			instState launcher.InstanceState
			reused    bool
			launchArg []string
		)

		if prev, ok := reusedStates[inst.Name]; ok {
			instState = prev
			reused = true
		} else {
			if prev, hasPrev := existingState.Instances[inst.Name]; hasPrev && prev.PID > 0 && launcher.IsProcessAlive(prev.PID) {
				if !opts.DryRun {
					if err := launcher.StopInstance(prev, 5*time.Second); err != nil {
						s.savePartialState(resolved.StateFilePath, newState, existingState.ManagedServers, existingState.ManagedTargets)
						return nil, fmt.Errorf("stop existing instance %q before restart: %w", inst.Name, err)
					}
				}
			}

			token := inst.Token
			if inst.Spec.TokenEnv != "" && token == "" {
				token, err = launcher.GenerateHexToken(32)
				if err != nil {
					s.savePartialState(resolved.StateFilePath, newState, existingState.ManagedServers, existingState.ManagedTargets)
					return nil, err
				}
			}

			var port int
			if inst.Spec.SupportsControl {
				exclude := maps.Clone(usedPorts)
				if exclude == nil {
					exclude = make(map[int]bool)
				}
				if inst.Port == 0 {
					for fixedPort := range fixedPortsByOther {
						exclude[fixedPort] = true
					}
				}

				port, err = s.Allocator.Allocate(inst.PortRange, inst.Port, exclude)
				if err != nil {
					s.savePartialState(resolved.StateFilePath, newState, existingState.ManagedServers, existingState.ManagedTargets)
					return nil, fmt.Errorf("allocate port for %q: %w", inst.Name, err)
				}
				usedPorts[port] = true
			}

			vars := templateVars(port, resolved.Workspace, token, inst.Name)
			launchArg = launcher.ExpandTemplates(inst.ControlArgs, vars)

			req := launcher.LaunchRequest{
				Name:            inst.Name,
				App:             inst.App,
				AppBin:          inst.AppBin,
				Args:            launchArg,
				Env:             inst.Env,
				Port:            port,
				SupportsControl: inst.Spec.SupportsControl,
				ControlPortEnv:  inst.Spec.ControlPortEnv,
				TokenEnv:        inst.Spec.TokenEnv,
				Token:           token,
				LogDir:          resolved.LogDir,
				StartupTimeout:  resolved.StartupTimeout,
				DryRun:          opts.DryRun,
			}

			started, startErr := launcher.StartDetached(ctx, req)
			if port > 0 {
				_ = s.Allocator.Release(port)
			}
			if startErr != nil {
				s.savePartialState(resolved.StateFilePath, newState, existingState.ManagedServers, existingState.ManagedTargets)
				return nil, fmt.Errorf("start %q: %w", inst.Name, startErr)
			}
			instState = *started
		}

		newState.Instances[inst.Name] = instState

		var mcpArgs []string
		mcpConfigured := false
		if inst.CLIBin != "" && len(inst.MCPArgs) > 0 {
			vars := templateVars(instState.Port, resolved.Workspace, instState.Token, inst.Name)
			mcpArgs = launcher.ExpandTemplates(inst.MCPArgs, vars)

			mcpEnv := make(map[string]string, len(inst.Env)+1)
			for k, v := range inst.Env {
				mcpEnv[k] = v
			}
			if inst.Spec.TokenEnv != "" && instState.Token != "" {
				mcpEnv[inst.Spec.TokenEnv] = instState.Token
			}
			if len(mcpEnv) == 0 {
				mcpEnv = nil
			}

			managedServers[inst.Name] = mcpconfig.ServerConfig{
				Command: inst.CLIBin,
				Args:    mcpArgs,
				Env:     mcpEnv,
			}
			mcpConfigured = true
		} else if inst.CLIBin == "" && len(inst.MCPArgs) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s (%s): CLI binary not found; skipped MCP config entry", inst.Name, inst.App))
		}

		if reused {
			vars := templateVars(instState.Port, resolved.Workspace, instState.Token, inst.Name)
			launchArg = launcher.ExpandTemplates(inst.ControlArgs, vars)
		}

		results = append(results, InstanceUpResult{
			Name:            inst.Name,
			App:             inst.App,
			Port:            instState.Port,
			PID:             instState.PID,
			LogFile:         instState.LogFile,
			AppBin:          instState.AppBin,
			CLIBin:          inst.CLIBin,
			ControlArgs:     launchArg,
			MCPArgs:         mcpArgs,
			SupportsControl: inst.Spec.SupportsControl,
			Reused:          reused,
			MCPConfigured:   mcpConfigured,
		})
	}

	managedNames := sortedServerNames(managedServers)
	newState.ManagedServers = managedNames
	newState.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	isArtCraft := buildArtCraftDetector(resolved)
	targetResults := make([]TargetUpResult, 0, len(resolved.Targets))

	if opts.DryRun {
		for _, target := range resolved.Targets {
			prevManaged := existingState.PreviousManagedForTarget(target.Path)
			rendered, err := mcpconfig.RenderWithOptions(target.Path, managedServers, mcpconfig.MergeOptions{
				Format:          target.Format,
				PreviousManaged: prevManaged,
				IsArtCraft:      isArtCraft,
			})
			if err != nil {
				return nil, fmt.Errorf("render mcp config for %s (%s): %w", target.Name, target.Path, err)
			}
			targetResults = append(targetResults, TargetUpResult{
				Name:           target.Name,
				Agent:          target.Agent,
				Path:           target.Path,
				Format:         target.Format,
				RenderedConfig: string(rendered),
			})
		}

		primaryPath := resolved.MCPConfigPath
		primaryRendered := ""
		if len(targetResults) > 0 {
			primaryPath = targetResults[0].Path
			primaryRendered = targetResults[0].RenderedConfig
		}
		return &UpResult{
			Workspace:         resolved.Workspace,
			ConfigPath:        cfgPath,
			MCPConfigPath:     primaryPath,
			StateFilePath:     resolved.StateFilePath,
			DryRun:            true,
			Targets:           targetResults,
			Instances:         results,
			Warnings:          warnings,
			RenderedMCPConfig: primaryRendered,
		}, nil
	}

	if newState.ManagedTargets == nil {
		newState.ManagedTargets = make(map[string][]string, len(resolved.Targets))
	}
	for _, target := range resolved.Targets {
		prevManaged := existingState.PreviousManagedForTarget(target.Path)
		err := mcpconfig.MergeAndWriteWithOptions(target.Path, managedServers, mcpconfig.MergeOptions{
			Format:          target.Format,
			PreviousManaged: prevManaged,
			IsArtCraft:      isArtCraft,
		})
		if err != nil {
			s.savePartialState(resolved.StateFilePath, newState, existingState.ManagedServers, existingState.ManagedTargets)
			return nil, fmt.Errorf("write mcp config for %s (%s): %w", target.Name, target.Path, err)
		}
		newState.ManagedTargets[target.Path] = slices.Clone(managedNames)
		targetResults = append(targetResults, TargetUpResult{
			Name:   target.Name,
			Agent:  target.Agent,
			Path:   target.Path,
			Format: target.Format,
		})
	}

	if err := launcher.SaveState(resolved.StateFilePath, newState); err != nil {
		return nil, fmt.Errorf("save state: %w", err)
	}

	primaryPath := resolved.MCPConfigPath
	if len(targetResults) > 0 {
		primaryPath = targetResults[0].Path
	}
	return &UpResult{
		Workspace:     resolved.Workspace,
		ConfigPath:    cfgPath,
		MCPConfigPath: primaryPath,
		StateFilePath: resolved.StateFilePath,
		DryRun:        false,
		Targets:       targetResults,
		Instances:     results,
		Warnings:      warnings,
	}, nil
}

// Status loads tracked state and checks process liveness and control-port readiness.
func (s *Service) Status(opts Options) (*StatusResult, error) {
	workspace, statePath, err := resolveStateLocation(opts.ConfigPath, opts.Workspace)
	if err != nil {
		return nil, err
	}

	st, err := launcher.LoadState(statePath)
	if err != nil {
		return nil, err
	}
	if st.Workspace != "" {
		workspace = st.Workspace
	}

	names := make([]string, 0, len(st.Instances))
	for name := range st.Instances {
		names = append(names, name)
	}
	sort.Strings(names)

	instances := make([]InstanceStatus, 0, len(names))
	for _, name := range names {
		inst := st.Instances[name]
		alive, listening := launcher.CheckInstance(inst)
		instances = append(instances, InstanceStatus{
			Name:            inst.Name,
			App:             inst.App,
			Port:            inst.Port,
			PID:             inst.PID,
			Alive:           alive,
			Listening:       listening,
			SupportsControl: inst.SupportsControl,
			LogFile:         inst.LogFile,
			StartedAt:       inst.StartedAt,
		})
	}

	return &StatusResult{
		Workspace:      workspace,
		StateFilePath:  statePath,
		UpdatedAt:      st.UpdatedAt,
		ManagedServers: st.ManagedServers,
		ManagedTargets: st.ManagedTargets,
		Instances:      instances,
	}, nil
}

// Stop terminates matching tracked instances (or all tracked instances when targets
// is empty) and updates the state file.
func (s *Service) Stop(opts Options, targets []string) (*StopResult, error) {
	workspace, statePath, err := resolveStateLocation(opts.ConfigPath, opts.Workspace)
	if err != nil {
		return nil, err
	}

	st, err := launcher.LoadState(statePath)
	if err != nil {
		return nil, err
	}
	if st.Workspace != "" {
		workspace = st.Workspace
	}

	var names []string
	if len(targets) > 0 {
		seen := make(map[string]bool, len(targets))
		for _, raw := range targets {
			name := strings.TrimSpace(raw)
			if name == "" || seen[name] {
				continue
			}
			if _, ok := st.Instances[name]; !ok {
				return nil, fmt.Errorf("instance %q not found in state %s", name, statePath)
			}
			seen[name] = true
			names = append(names, name)
		}
	} else {
		names = make([]string, 0, len(st.Instances))
		for name := range st.Instances {
			names = append(names, name)
		}
		sort.Strings(names)
	}

	stopped := make([]StoppedInstance, 0, len(names))
	for _, name := range names {
		inst := st.Instances[name]
		wasAlive := launcher.IsProcessAlive(inst.PID)
		if wasAlive {
			if err := launcher.StopInstance(inst, 5*time.Second); err != nil {
				return nil, fmt.Errorf("stop %q (pid %d): %w", name, inst.PID, err)
			}
		}
		delete(st.Instances, name)
		stopped = append(stopped, StoppedInstance{
			Name:     inst.Name,
			App:      inst.App,
			Port:     inst.Port,
			PID:      inst.PID,
			WasAlive: wasAlive,
			Stopped:  true,
		})
	}

	if len(names) > 0 {
		st.Workspace = workspace
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := launcher.SaveState(statePath, st); err != nil {
			return nil, fmt.Errorf("save state: %w", err)
		}
	}

	return &StopResult{
		Workspace:     workspace,
		StateFilePath: statePath,
		Stopped:       stopped,
	}, nil
}

// Init generates a starter artcraft.yaml file.
func (s *Service) Init(workspace, outPath, appsCSV, portRange string, force bool) (string, error) {
	return s.InitWithOptions(InitOptions{
		Workspace: workspace,
		OutPath:   outPath,
		AppsCSV:   appsCSV,
		PortRange: portRange,
		Force:     force,
	})
}

// InitWithOptions generates a starter artcraft.yaml file with optional coding-agent target configuration.
func (s *Service) InitWithOptions(opts InitOptions) (string, error) {
	portRange := opts.PortRange
	if strings.TrimSpace(portRange) == "" {
		portRange = ports.DefaultRange().String()
	}
	pr, err := ports.ParseRange(portRange)
	if err != nil {
		return "", fmt.Errorf("invalid port range %q: %w", portRange, err)
	}

	appsCSV := opts.AppsCSV
	if strings.TrimSpace(appsCSV) == "" {
		appsCSV = "solidcraft"
	}
	var apps []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(appsCSV, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" || seen[name] {
			continue
		}
		if _, ok := registry.Lookup(name, nil); !ok {
			return "", fmt.Errorf("unknown built-in app %q", name)
		}
		seen[name] = true
		apps = append(apps, name)
	}
	if len(apps) == 0 {
		apps = []string{"solidcraft"}
	}

	var agents []string
	if strings.TrimSpace(opts.AgentsCSV) != "" {
		seenAgents := make(map[string]bool)
		for _, part := range strings.Split(opts.AgentsCSV, ",") {
			raw := strings.TrimSpace(part)
			if raw == "" {
				continue
			}
			spec, ok := mcpconfig.LookupAgent(raw)
			if !ok {
				return "", fmt.Errorf("unknown coding agent %q", raw)
			}
			if seenAgents[spec.Name] {
				continue
			}
			seenAgents[spec.Name] = true
			agents = append(agents, spec.Name)
		}
	}

	target := strings.TrimSpace(opts.OutPath)
	if target == "" {
		ws := strings.TrimSpace(opts.Workspace)
		if ws == "" {
			ws = "."
		}
		target = filepath.Join(registry.ExpandHome(ws), "artcraft.yaml")
	} else {
		target = registry.ExpandHome(target)
	}

	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve output path %q: %w", target, err)
	}

	if !opts.Force {
		if _, err := os.Stat(absTarget); err == nil {
			return "", fmt.Errorf("%s already exists (pass --force to overwrite)", absTarget)
		}
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("port_range: %q\n", pr.String()))
	b.WriteString("workspace: \".\"\n")
	switch len(agents) {
	case 0:
		b.WriteString("mcp_config: \".agents/mcp_config.json\"\n")
	case 1:
		b.WriteString(fmt.Sprintf("agent: %s\n", agents[0]))
	default:
		b.WriteString("agents:\n")
		for _, a := range agents {
			b.WriteString(fmt.Sprintf("  - %s\n", a))
		}
	}
	b.WriteString("startup_timeout: \"15s\"\n\n")
	b.WriteString("apps:\n")
	for _, app := range apps {
		b.WriteString(fmt.Sprintf("  %s: {}\n", app))
	}

	if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
		return "", fmt.Errorf("create directory %q: %w", filepath.Dir(absTarget), err)
	}
	if err := os.WriteFile(absTarget, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("write %q: %w", absTarget, err)
	}
	return absTarget, nil
}

// ListAgents returns all built-in coding agent specs sorted deterministically.
func (s *Service) ListAgents() []mcpconfig.AgentSpec {
	return mcpconfig.ListAgents()
}

// ListApps returns all built-in apps merged with any config registry entries,
// annotated with whether the app binary and CLI binary are available locally.
func (s *Service) ListApps(opts Options) ([]AppStatusInfo, error) {
	var overrides map[string]registry.AppSpec

	if strings.TrimSpace(opts.ConfigPath) != "" {
		cfg, err := config.Load(opts.ConfigPath)
		if err != nil {
			return nil, err
		}
		overrides = cfg.Registry
	} else {
		ws := strings.TrimSpace(opts.Workspace)
		if ws == "" {
			ws = "."
		}
		if cfgPath, err := config.FindConfigFile(ws); err == nil {
			cfg, loadErr := config.Load(cfgPath)
			if loadErr != nil {
				return nil, loadErr
			}
			overrides = cfg.Registry
		}
	}

	nameSet := make(map[string]struct{})
	for k := range registry.Builtin() {
		nameSet[k] = struct{}{}
	}
	for k := range overrides {
		norm := strings.ToLower(strings.TrimSpace(k))
		if norm != "" {
			nameSet[norm] = struct{}{}
		}
	}

	names := make([]string, 0, len(nameSet))
	for k := range nameSet {
		names = append(names, k)
	}
	sort.Strings(names)

	out := make([]AppStatusInfo, 0, len(names))
	for _, name := range names {
		spec, ok := registry.Lookup(name, overrides)
		if !ok {
			continue
		}
		expandedAppBin := registry.ExpandHome(spec.AppBin)
		appInstalled := binaryAvailable(expandedAppBin)
		cliBin, cliInstalled := registry.ResolveCLIBin(spec.CLIBinCandidates)

		out = append(out, AppStatusInfo{
			Name:              spec.Name,
			DisplayName:       spec.DisplayName,
			AppBin:            spec.AppBin,
			AppInstalled:      appInstalled,
			CLIBin:            cliBin,
			CLIInstalled:      cliInstalled,
			SupportsControl:   spec.SupportsControl,
			SupportsAllowPath: spec.SupportsAllowPath,
			ControlPortEnv:    spec.ControlPortEnv,
			TokenEnv:          spec.TokenEnv,
			MCPArgs:           spec.MCPArgs,
			Notes:             spec.Notes,
		})
	}
	return out, nil
}

func (s *Service) savePartialState(path string, st *launcher.StateFile, fallbackManaged []string, fallbackTargets map[string][]string) {
	if st == nil || len(st.Instances) == 0 {
		return
	}
	copyState := *st
	copyState.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if len(copyState.ManagedServers) == 0 && len(fallbackManaged) > 0 {
		copyState.ManagedServers = slices.Clone(fallbackManaged)
	}
	if len(copyState.ManagedTargets) == 0 && len(fallbackTargets) > 0 {
		copyState.ManagedTargets = cloneManagedTargets(fallbackTargets)
	}
	_ = launcher.SaveState(path, &copyState)
}

func cloneManagedTargets(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string][]string, len(src))
	for k, v := range src {
		out[k] = slices.Clone(v)
	}
	return out
}

func buildArtCraftDetector(resolved *config.ResolvedConfig) func(serverName, command string) bool {
	knownBins := make([]string, 0, len(resolved.Apps)*2)
	for _, inst := range resolved.Apps {
		if bin := strings.TrimSpace(inst.CLIBin); bin != "" {
			knownBins = append(knownBins, filepath.Clean(registry.ExpandHome(bin)))
		}
		if bin := strings.TrimSpace(inst.AppBin); bin != "" {
			knownBins = append(knownBins, filepath.Clean(registry.ExpandHome(bin)))
		}
	}

	return func(_, command string) bool {
		if registry.IsArtCraftCLI(command, resolved.Registry) {
			return true
		}
		trimmed := strings.TrimSpace(command)
		if trimmed == "" {
			return false
		}
		cleaned := filepath.Clean(registry.ExpandHome(trimmed))
		for _, known := range knownBins {
			if strings.EqualFold(cleaned, known) {
				return true
			}
		}
		return false
	}
}

func resolveConfigPath(configPath, workspace string) (string, error) {
	if strings.TrimSpace(configPath) != "" {
		return registry.ExpandHome(strings.TrimSpace(configPath)), nil
	}
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		ws = "."
	}
	return config.FindConfigFile(ws)
}

func resolveStateLocation(configPath, workspace string) (string, string, error) {
	if strings.TrimSpace(configPath) != "" {
		cfg, err := config.Load(configPath)
		if err != nil {
			return "", "", err
		}
		resolved, err := cfg.Resolve(workspace, nil, 0)
		if err != nil {
			return "", "", err
		}
		return resolved.Workspace, resolved.StateFilePath, nil
	}

	ws := strings.TrimSpace(workspace)
	if ws == "" {
		ws = "."
	}
	ws = registry.ExpandHome(ws)
	if cfgPath, err := config.FindConfigFile(ws); err == nil {
		cfg, loadErr := config.Load(cfgPath)
		if loadErr != nil {
			return "", "", loadErr
		}
		resolved, resolveErr := cfg.Resolve(workspace, nil, 0)
		if resolveErr != nil {
			return "", "", resolveErr
		}
		return resolved.Workspace, resolved.StateFilePath, nil
	}

	absWS, err := filepath.Abs(ws)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace %q: %w", ws, err)
	}
	return absWS, filepath.Join(absWS, ".agents", "artcraft-state.json"), nil
}

func templateVars(port int, workspace, token, name string) map[string]string {
	return map[string]string{
		"port":      strconv.Itoa(port),
		"workspace": workspace,
		"token":     token,
		"name":      name,
	}
}

func sortedServerNames(m map[string]mcpconfig.ServerConfig) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func binaryAvailable(bin string) bool {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return false
	}
	if strings.Contains(bin, "/") {
		info, err := os.Stat(bin)
		return err == nil && !info.IsDir()
	}
	_, err := exec.LookPath(bin)
	return err == nil
}
