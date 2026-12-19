package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"artcraft-scheduler/internal/mcpconfig"
	"artcraft-scheduler/internal/scheduler"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	subcmd := "up"
	flagArgs := args

	if len(args) > 0 {
		first := args[0]
		switch {
		case first == "help" || first == "-h" || first == "--help":
			printUsage(stdout)
			return 0
		case strings.HasPrefix(first, "-"):
			subcmd = "up"
			flagArgs = args
		default:
			subcmd = first
			flagArgs = args[1:]
		}
	}

	switch subcmd {
	case "up":
		return runUp(flagArgs, stdout, stderr)
	case "init":
		return runInit(flagArgs, stdout, stderr)
	case "status":
		return runStatus(flagArgs, stdout, stderr)
	case "stop":
		return runStop(flagArgs, stdout, stderr)
	case "apps":
		return runApps(flagArgs, stdout, stderr)
	case "agents":
		return runAgents(flagArgs, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n\n", subcmd)
		printUsage(stderr)
		return 2
	}
}

func runUp(args []string, stdout, stderr io.Writer) int {
	var opts scheduler.Options
	var agentsFlag stringSliceFlag
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.ConfigPath, "config", "", "Path to artcraft.yaml config file")
	fs.StringVar(&opts.ConfigPath, "c", "", "Path to artcraft.yaml config file (shorthand)")
	fs.StringVar(&opts.Workspace, "workspace", "", "Workspace directory override")
	fs.StringVar(&opts.Workspace, "w", "", "Workspace directory override (shorthand)")
	fs.StringVar(&opts.PortRange, "port-range", "", "Control port range override (e.g. 7000-9000)")
	fs.StringVar(&opts.PortRange, "p", "", "Control port range override (shorthand)")
	fs.DurationVar(&opts.StartupTimeout, "timeout", 0, "Startup readiness timeout override (e.g. 15s)")
	fs.DurationVar(&opts.StartupTimeout, "t", 0, "Startup readiness timeout override (shorthand)")
	fs.Var(&agentsFlag, "agent", "Target coding agent (repeatable or comma-separated)")
	fs.Var(&agentsFlag, "agents", "Target coding agent(s) (repeatable or comma-separated)")
	fs.BoolVar(&opts.DryRun, "dry-run", false, "Preview port allocations and MCP configs without launching apps or writing files")
	fs.BoolVar(&opts.Restart, "restart", false, "Restart already-running managed instances")
	fs.BoolVar(&opts.JSON, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	opts.Agents = agentsFlag
	opts.Out = stdout
	opts.Err = stderr

	res, err := scheduler.Up(context.Background(), opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if opts.JSON {
		return writeJSON(stdout, stderr, res)
	}

	modeLabel := "Scheduled"
	if res.DryRun {
		modeLabel = "Dry-run preview"
	}
	fmt.Fprintf(stdout, "%s (%s)\n", modeLabel, res.Workspace)
	fmt.Fprintf(stdout, "  config:     %s\n", res.ConfigPath)
	switch len(res.Targets) {
	case 0:
		fmt.Fprintf(stdout, "  mcp_config: %s\n", res.MCPConfigPath)
	case 1:
		t := res.Targets[0]
		fmt.Fprintf(stdout, "  mcp_config: %s (%s, %s)\n", t.Path, t.Agent, t.Format)
	default:
		fmt.Fprintf(stdout, "  targets:\n")
		for _, t := range res.Targets {
			fmt.Fprintf(stdout, "    - %-12s agent=%-12s format=%-16s path=%s\n", t.Name, t.Agent, t.Format, t.Path)
		}
	}
	fmt.Fprintf(stdout, "  state_file: %s\n", res.StateFilePath)

	for _, inst := range res.Instances {
		status := "started"
		if inst.Reused {
			status = "reused"
		} else if res.DryRun {
			status = "planned"
		}

		portStr := "-"
		if inst.Port > 0 {
			portStr = fmt.Sprintf("%d", inst.Port)
		}
		pidStr := "-"
		if inst.PID > 0 {
			pidStr = fmt.Sprintf("%d", inst.PID)
		}
		mcpStr := "no-mcp"
		if inst.MCPConfigured {
			mcpStr = "mcp-ok"
		}
		fmt.Fprintf(stdout, "  - %-16s app=%-14s status=%-7s port=%-5s pid=%-7s %s\n",
			inst.Name, inst.App, status, portStr, pidStr, mcpStr)
	}

	for _, w := range res.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", w)
	}
	if res.DryRun {
		if len(res.Targets) > 0 {
			for _, t := range res.Targets {
				if t.RenderedConfig != "" {
					fmt.Fprintf(stdout, "\nRendered %s (%s, %s):\n%s", t.Path, t.Agent, t.Format, t.RenderedConfig)
				}
			}
		} else if res.RenderedMCPConfig != "" {
			fmt.Fprintf(stdout, "\nRendered %s:\n%s", res.MCPConfigPath, res.RenderedMCPConfig)
		}
	}
	return 0
}

func runInit(args []string, stdout, stderr io.Writer) int {
	var (
		workspace  string
		outPath    string
		appsCSV    string
		portRange  string
		agentsFlag stringSliceFlag
		force      bool
		jsonOut    bool
	)
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&workspace, "workspace", "", "Workspace directory (default: .)")
	fs.StringVar(&workspace, "w", "", "Workspace directory (shorthand)")
	fs.StringVar(&outPath, "out", "", "Output config path (default: <workspace>/artcraft.yaml)")
	fs.StringVar(&outPath, "o", "", "Output config path (shorthand)")
	fs.StringVar(&appsCSV, "apps", "solidcraft", "Comma-separated built-in app names")
	fs.StringVar(&appsCSV, "a", "solidcraft", "Comma-separated built-in app names (shorthand)")
	fs.StringVar(&portRange, "port-range", "7000-9000", "Default control port range")
	fs.StringVar(&portRange, "p", "7000-9000", "Default control port range (shorthand)")
	fs.Var(&agentsFlag, "agent", "Target coding agent (repeatable or comma-separated)")
	fs.Var(&agentsFlag, "agents", "Target coding agent(s) (repeatable or comma-separated)")
	fs.BoolVar(&force, "force", false, "Overwrite existing config file")
	fs.BoolVar(&force, "f", false, "Overwrite existing config file (shorthand)")
	fs.BoolVar(&jsonOut, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	writtenPath, err := scheduler.InitWithOptions(scheduler.InitOptions{
		Workspace: workspace,
		OutPath:   outPath,
		AppsCSV:   appsCSV,
		PortRange: portRange,
		AgentsCSV: strings.Join(agentsFlag, ","),
		Force:     force,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if jsonOut {
		return writeJSON(stdout, stderr, map[string]string{
			"config_path": writtenPath,
		})
	}
	fmt.Fprintf(stdout, "Wrote %s\n", writtenPath)
	return 0
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	var opts scheduler.Options
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.ConfigPath, "config", "", "Path to artcraft.yaml config file")
	fs.StringVar(&opts.ConfigPath, "c", "", "Path to artcraft.yaml config file (shorthand)")
	fs.StringVar(&opts.Workspace, "workspace", "", "Workspace directory")
	fs.StringVar(&opts.Workspace, "w", "", "Workspace directory (shorthand)")
	fs.BoolVar(&opts.JSON, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	res, err := scheduler.Status(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if opts.JSON {
		return writeJSON(stdout, stderr, res)
	}

	fmt.Fprintf(stdout, "Status (%s)\n", res.Workspace)
	fmt.Fprintf(stdout, "  state_file: %s\n", res.StateFilePath)
	if len(res.Instances) == 0 {
		fmt.Fprintln(stdout, "  no managed instances recorded")
		return 0
	}
	for _, inst := range res.Instances {
		health := "dead"
		if inst.Alive {
			if !inst.SupportsControl || inst.Listening {
				health = "healthy"
			} else {
				health = "alive (port not listening)"
			}
		}
		portStr := "-"
		if inst.Port > 0 {
			portStr = fmt.Sprintf("%d", inst.Port)
		}
		fmt.Fprintf(stdout, "  - %-16s app=%-14s pid=%-7d port=%-5s state=%s\n",
			inst.Name, inst.App, inst.PID, portStr, health)
	}
	return 0
}

func runStop(args []string, stdout, stderr io.Writer) int {
	var opts scheduler.Options
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.ConfigPath, "config", "", "Path to artcraft.yaml config file")
	fs.StringVar(&opts.ConfigPath, "c", "", "Path to artcraft.yaml config file (shorthand)")
	fs.StringVar(&opts.Workspace, "workspace", "", "Workspace directory")
	fs.StringVar(&opts.Workspace, "w", "", "Workspace directory (shorthand)")
	fs.BoolVar(&opts.JSON, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	res, err := scheduler.Stop(opts, fs.Args())
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if opts.JSON {
		return writeJSON(stdout, stderr, res)
	}

	if len(res.Stopped) == 0 {
		fmt.Fprintf(stdout, "No managed instances to stop (%s)\n", res.StateFilePath)
		return 0
	}
	for _, inst := range res.Stopped {
		action := "removed stale"
		if inst.WasAlive {
			action = "stopped"
		}
		fmt.Fprintf(stdout, "  - %-16s app=%-14s pid=%-7d port=%-5d (%s)\n",
			inst.Name, inst.App, inst.PID, inst.Port, action)
	}
	return 0
}

func runApps(args []string, stdout, stderr io.Writer) int {
	var opts scheduler.Options
	fs := flag.NewFlagSet("apps", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.ConfigPath, "config", "", "Path to artcraft.yaml config file")
	fs.StringVar(&opts.ConfigPath, "c", "", "Path to artcraft.yaml config file (shorthand)")
	fs.StringVar(&opts.Workspace, "workspace", "", "Workspace directory")
	fs.StringVar(&opts.Workspace, "w", "", "Workspace directory (shorthand)")
	fs.BoolVar(&opts.JSON, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	apps, err := scheduler.ListApps(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if opts.JSON {
		return writeJSON(stdout, stderr, apps)
	}

	for _, app := range apps {
		appState := "missing"
		if app.AppInstalled {
			appState = "installed"
		}
		cliState := "missing"
		if app.CLIInstalled {
			cliState = "installed"
		}
		ctrl := "no-control"
		if app.SupportsControl {
			ctrl = "control"
		}
		fmt.Fprintf(stdout, "%-16s app=%-9s cli=%-9s %-10s", app.Name, appState, cliState, ctrl)
		if app.CLIBin != "" {
			fmt.Fprintf(stdout, " cli_bin=%s", app.CLIBin)
		}
		fmt.Fprintln(stdout)
	}
	return 0
}

func runAgents(args []string, stdout, stderr io.Writer) int {
	var jsonOut bool
	fs := flag.NewFlagSet("agents", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&jsonOut, "json", false, "Emit JSON output")

	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	agents := scheduler.ListAgents()
	if jsonOut {
		return writeJSON(stdout, stderr, agents)
	}

	for _, a := range agents {
		label := a.Name
		if a.Name == mcpconfig.DefaultAgent {
			label += " (default)"
		}
		fmt.Fprintf(stdout, "%-21s format=%-16s path=%s", label, a.Format, a.DefaultPath)
		if len(a.Aliases) > 0 {
			fmt.Fprintf(stdout, "  aliases=%s", strings.Join(a.Aliases, ","))
		}
		fmt.Fprintln(stdout)
	}
	return 0
}

func parseFlags(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "error: encode json: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `artcraft-scheduler - Dynamic MCP & control-port scheduler for ArtCraft apps

Usage:
  artcraft-scheduler [up] [flags]      Allocate free ports, launch apps, update coding-agent MCP configs
  artcraft-scheduler init [flags]      Generate a starter artcraft.yaml
  artcraft-scheduler status [flags]    Show status of managed ArtCraft instances
  artcraft-scheduler stop [flags] [name...]  Stop managed instances (all if no name given)
  artcraft-scheduler apps [flags]      List known ArtCraft apps and local binary availability
  artcraft-scheduler agents [flags]    List supported coding agents, default paths, and config formats
  artcraft-scheduler help              Show this help message

Common flags:
  -c, --config <path>       Path to artcraft.yaml
  -w, --workspace <dir>     Workspace directory (default: config dir or .)
  -p, --port-range <range>  Control port range override (default: 7000-9000)
  -t, --timeout <dur>       Startup readiness timeout override (e.g. 15s)
      --agent <name>        Target coding agent (repeatable or comma-separated; default: antigravity)
      --agents <list>       Alias for --agent (used on up and init)
      --dry-run             Preview port allocation and rendered MCP configs without side effects
      --restart             Restart already-running instances
      --json                Emit machine-readable JSON output`)
}

// Keep time imported cleanly if timeout defaults are formatted in future extensions.
var _ = time.Second
