<p align="center">
  <img src="assets/logo.png" alt="artcraft-scheduler logo" width="180" />
</p>

# artcraft-scheduler

Dynamic MCP application scheduler and launcher for the ArtCraft desktop app suite on macOS, Linux, and Windows.

## Why It Exists

When working across multiple projects or running several ArtCraft desktop apps (or multiple instances of the same app) for different AI coding agents to control, manually hunting for open control ports and updating each agent's MCP configuration file quickly becomes tedious and error-prone.

`artcraft-scheduler` makes initializing a workspace and your coding agents effortless: declare the ArtCraft apps your folder needs in `artcraft.yaml`, and it automatically finds free control ports, launches each app on its assigned port, and wires those dynamic ports directly into your coding agent MCP configs—replacing hardcoded single-app launch scripts (e.g. fixed-port `setup.sh`) and static `mcp_config.json` files with:

- **Dynamic free port allocation** in `7000-9000` by default (YAML- and runtime-overridable), probing both `127.0.0.1:<port>` and `:<port>` before binding.
- **Cross-process reservation safety** via advisory file locking (`flock` on macOS/Linux, `LockFileEx` on Windows at `filepath.Join(os.TempDir(), "artcraft-scheduler-ports.lock")`) and atomic TTL-based reservations (`filepath.Join(os.TempDir(), "artcraft-scheduler-reservations.json")`, 30s TTL) with automatic pruning of expired and dead-PID entries.
- **Multi-app and multi-instance orchestration** from a single `artcraft.yaml` (including running multiple isolated instances of the same app on separate ports/sub-ranges).
- **Detached background launching & readiness polling**, with automatic `FILMCRAFT_CONTROL_TOKEN` generation, log capture (`artcraft-<name>-<port>.log`), and idempotent re-runs that reuse healthy instances.
- **Multi-agent & ArtCraft-aware atomic MCP config generation** defaulting to Antigravity (`.agents/mcp_config.json`) with built-in support for Claude Code, Cursor, VS Code / GitHub Copilot, Codex (TOML), Gemini CLI, OpenCode, Zed, Roo Code, and Windsurf—preserving unrelated third-party servers, top-level JSON keys, and Codex TOML comments/tables while replacing ArtCraft server entries cleanly.

## Build & Install

Requires Go 1.22+.

```bash
# macOS / Linux
go build -o artcraft-scheduler .

# Windows (PowerShell / cmd)
go build -o artcraft-scheduler.exe .

# Or install into $GOBIN / $GOPATH/bin
go install .

# Or run directly without installing
go run . help
```

Cross-compilation examples:

```bash
GOOS=linux GOARCH=amd64 go build -o artcraft-scheduler .
GOOS=windows GOARCH=amd64 go build -o artcraft-scheduler.exe .
```

## Cross-Platform Support (macOS, Linux, Windows)

- **Binary discovery per OS**:
  - **macOS**: `/Applications/<DisplayName>.app/Contents/MacOS/...` for desktop apps, plus app-bundle CLIs, `~/.local/<app>/`, `~/.local/bin/`, `/usr/local/bin/`, and `PATH`.
  - **Linux**: `~/.local/<app>/`, `~/.local/share/<app>/`, `~/.local/bin/`, `/opt/<DisplayName>/`, `/usr/local/bin/`, `/usr/bin/`, and `PATH`.
  - **Windows**: `%LOCALAPPDATA%\Programs\<DisplayName>\`, `%LOCALAPPDATA%\ArtCraft\<DisplayName>\`, `%ProgramFiles%\<DisplayName>\`, `%USERPROFILE%\.local\<app>\` (plus `%USERPROFILE%\.local\bin\` for CLIs), and `PATH` (`.exe`).
  - Override defaults per instance via `apps.<name>.app_bin` / `cli_bin`, or globally/per-app in `registry.<app>` via `app_bin`, `app_bin_candidates`, and `cli_bin_candidates` in `artcraft.yaml`.
- **Cross-process port locking & temp paths**:
  - `DefaultLockPath` (`artcraft-scheduler-ports.lock`), `DefaultReservationPath` (`artcraft-scheduler-reservations.json`), and default `log_dir` all use `os.TempDir()` (`/tmp` or `$TMPDIR` on macOS/Linux; `%TEMP%` on Windows).
  - Advisory exclusive locking uses `flock` on macOS/Linux and `kernel32.dll` `LockFileEx` on Windows, with OS-native PID liveness pruning (`kill(pid, 0)` on Unix; `OpenProcess` + `GetExitCodeProcess` on Windows).
- **Detached launch & stop behavior**:
  - **macOS / Linux**: Apps launch in a new session (`Setsid: true`) and stop via `SIGTERM`, escalating to `SIGKILL` on force stop (targeting the process group when `Getpgid(pid) == pid`).
  - **Windows**: Apps launch detached with `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS` and stop via `taskkill /PID <pid> /T` (adding `/F` on force stop, with an `os.FindProcess` -> `Kill()` fallback).
- **Windows & Linux config tips**:
  - In YAML on Windows, prefer forward slashes (`"C:/Program Files/SolidCraft/SolidCraft.exe"`) or double-escaped backslashes (`"C:\\Program Files\\SolidCraft\\SolidCraft.exe"`) in double-quoted strings.
  - Path fields expand leading `~`, `~/`, and `~\` (via `os.UserHomeDir()`) as well as non-empty `%VAR%` environment variables (e.g. `%LOCALAPPDATA%`, `%ProgramFiles%`, `%USERPROFILE%`).
  - Agent default paths expand per OS—for example, Windsurf's `~/.codeium/windsurf/mcp_config.json` resolves under `$HOME` on macOS/Linux and `%USERPROFILE%\.codeium\windsurf\mcp_config.json` on Windows.

## Quickstart

1. Generate a starter `artcraft.yaml` in your project directory:

   ```bash
   ./artcraft-scheduler init
   # Or target specific coding agent(s):
   ./artcraft-scheduler init --apps solidcraft,figcraft --agent claude
   ./artcraft-scheduler init --agents antigravity,claude,codex
   ```

2. Edit `artcraft.yaml` (see [`artcraft.example.yaml`](artcraft.example.yaml) for a full example).

3. Start configured apps, allocate free ports, and write MCP config(s) (default target: `antigravity` -> `.agents/mcp_config.json`):

   ```bash
   ./artcraft-scheduler up
   # Equivalent shorthand (`up` is the default subcommand):
   ./artcraft-scheduler
   # Override target coding agent(s) on the CLI (repeatable or comma-separated):
   ./artcraft-scheduler up --agent claude
   ./artcraft-scheduler up --agents antigravity,cursor,vscode,codex
   ```

4. Inspect running instances, supported coding agents, preview changes, restart, or stop:

   ```bash
   ./artcraft-scheduler status          # Show PID, port, listening status, and log paths
   ./artcraft-scheduler apps            # List built-in + custom registry apps and binary availability
   ./artcraft-scheduler agents          # List supported coding agents, aliases, default paths, and formats
   ./artcraft-scheduler up --dry-run    # Preview port allocation and rendered target MCP config(s)
   ./artcraft-scheduler up --restart    # Restart managed instances with fresh ports/processes
   ./artcraft-scheduler stop            # Stop all managed instances (or pass instance names)
   ```

Pass `--json` to commands (including `agents --json`) for machine-readable JSON output, and `--help` / `help` for full CLI flags. Both `--agent` and `--agents` are supported on `up` and `init` (repeatable and/or comma-separated).

## Configuration Discovery

When no explicit config path is given, `artcraft-scheduler` searches the workspace/current directory in order:

1. `artcraft.yaml`
2. `artcraft.yml`
3. `.agents/artcraft.yaml`
4. `.agents/artcraft.yml`

## YAML Configuration Reference

### Top-Level Fields

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `port_range` | string, int, or `{min, max}` | `"7000-9000"` | Global inclusive TCP port range (`1..65535`). Accepts `"7000-9000"`, `"7878"` / `7878`, or `{min: 7000, max: 9000}`. |
| `workspace` | string | Config file directory (or `.`) | Project root directory (`~` expanded; relative paths resolve from config dir). |
| `agent` | string | `"antigravity"` (when `agents` is omitted) | Single target coding agent name or alias. Cannot be combined with `agents`. |
| `agents` | string, sequence, or mapping | `["antigravity"]` (when `agent` is omitted) | One or more target coding agents (with optional `path`, `format`, `enabled`, `agent` overrides). Cannot be combined with `agent`. |
| `mcp_config` | string | `".agents/mcp_config.json"` | Legacy MCP config path override (relative to `workspace` unless absolute). Applies to `antigravity` or a single-target YAML config without an explicit `path:` override. |
| `state_file` | string | `".agents/artcraft-state.json"` | Runtime state path storing PIDs, ports, tokens, and per-target managed server names (`managed_targets` / `managed_servers`). |
| `log_dir` | string | System temp dir (`os.TempDir()`) | Directory for detached app stdout/stderr logs. |
| `startup_timeout` | duration string or int seconds | `"15s"` | Max wait for control-port readiness (`"15s"`, `"500ms"`, or `15`). |
| `registry` | `map[string]AppSpec` | `{}` | Optional overrides for built-in apps or custom `AppSpec` definitions. |
| `apps` | sequence or mapping | `[]` | Ordered list of app instances to manage. |

### `agent` & `agents` Target Syntax

By default (when neither `agent` nor `agents` is set), `artcraft-scheduler` targets **`antigravity`** (`.agents/mcp_config.json`).

Use `agent:` for a single target or `agents:` for one or more targets (setting both in the same file is rejected):

```yaml
# Single target via `agent:`
agent: claude
```

`agents:` preserves declaration order and accepts a **scalar string**, **sequence** (strings or objects), or **mapping**:

```yaml
# Scalar string
agents: codex
```

```yaml
# Sequence of built-in names/aliases and custom target objects
agents:
  - antigravity
  - claude
  - cursor
  - vscode
  - codex
  - name: custom-agent
    path: ".custom/mcp.json"       # relative to workspace (or ~ / absolute)
    format: "mcp_servers_json"     # required for unknown/custom agents
```

```yaml
# Mapping syntax (key is target `name`; `agent` defaults to `name`)
agents:
  antigravity: {}
  my-vscode:
    agent: vscode
    path: ".vscode/custom.mcp.json"
  disabled-zed:
    agent: zed
    enabled: false
```

Target fields:

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `name` | string | Mapping key, or `agent` | Unique enabled target identifier. |
| `agent` | string | `name` | Built-in agent name/alias from the table below (or a custom name when both `path` and `format` are provided). |
| `enabled` | `*bool` | `true` | Set to `false` to skip this target without removing it. |
| `path` | string | Agent default path (or `mcp_config` for `antigravity` / single YAML target) | Output file path relative to `workspace` (`~` and absolute paths supported). |
| `format` | string | Agent default format | Format override (`mcp_servers_json`, `vscode_json`, `opencode_json`, `zed_json`, `codex_toml`, or aliases such as `mcpServers`, `vscode`, `servers`, `opencode`, `zed`, `context_servers`, `codex`, `toml`). |

Backwards compatibility for `mcp_config:`:
- Existing configs that only specify `mcp_config:` continue to work unchanged (the path applies to the default `antigravity` target, or to a single YAML target without an explicit `path:`).
- When `--agent` / `--agents` is passed on the CLI, non-`antigravity` targets use their own default paths instead of `mcp_config:`.

### Supported Coding Agents

Run `./artcraft-scheduler agents` to inspect all 10 built-in targets from [`internal/mcpconfig/agents.go`](internal/mcpconfig/agents.go):

| Agent | Aliases | Default Path | Format | Structure |
| --- | --- | --- | --- | --- |
| `antigravity` *(default)* | — | `.agents/mcp_config.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |
| `claude` | `claude-code` | `.mcp.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |
| `cursor` | — | `.cursor/mcp.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |
| `vscode` | `copilot`, `github-copilot`, `vs-code` | `.vscode/mcp.json` | `vscode_json` | JSON `"servers"` (`{type: "stdio", command, args, env}`) |
| `codex` | `openai-codex`, `codex-cli` | `.codex/config.toml` | `codex_toml` | TOML `[mcp_servers.<name>]` + `[mcp_servers.<name>.env]` |
| `gemini` | `gemini-cli` | `.gemini/settings.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |
| `opencode` | — | `opencode.json` | `opencode_json` | JSON `"mcp"` (`{type: "local", command: [...], environment, enabled: true}`) |
| `zed` | — | `.zed/settings.json` | `zed_json` | JSON `"context_servers"` (`{command, args, env}`) |
| `roo` | `roocode`, `roo-code` | `.roo/mcp.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |
| `windsurf` | — | `~/.codeium/windsurf/mcp_config.json` | `mcp_servers_json` | JSON `"mcpServers"` (`{command, args, env}`) |

### ArtCraft-Aware Config Merging

When updating each target file, `artcraft-scheduler` preserves existing user configuration while cleanly replacing ArtCraft entries:

- **Preserved untouched**: unrelated user-added MCP servers (e.g. `github`, `postgres`, remote `url`/`headers` servers), unrelated top-level JSON keys (`$schema`, `inputs`, `theme`, `model`, etc.), and in `.codex/config.toml` all existing `#` comments, top-level keys, formatting, and non-ArtCraft TOML tables.
- **Replaced or pruned**: any server entry whose name is in the current run's managed apps, was previously managed for that target path in `state_file` (`managed_targets`, with migration fallback from `managed_servers`), or whose `command` is recognized as an ArtCraft CLI/app binary (built-in ArtCraft CLIs/apps across macOS/Linux/Windows, custom `registry`/`apps` binaries, `/Applications/*Craft*.app/Contents/MacOS/` bundles, or Windows `Program Files` / `ArtCraft` `*Craft*` paths excluding `ArtCraft Launcher`).

### `apps` Syntax

`apps` preserves declaration order and supports both **mapping** and **sequence** syntax:

```yaml
# Mapping syntax (key becomes the instance `name` and MCP server key)
apps:
  solidcraft: {}
  solidcraft-2:
    app: solidcraft
    port_range: "7500-7600"
```

```yaml
# Sequence syntax (strings or objects)
apps:
  - solidcraft
  - name: fig-main
    app: figcraft
```

### Per-Instance Fields

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `name` | string | Mapping key, or `app` | Unique enabled instance name (also used as the key in `.agents/mcp_config.json`). |
| `app` / `type` | string | `name` | Target app name in the registry (`type` is an alias when `app` is omitted). |
| `enabled` | `*bool` | `true` | Set to `false` to skip this instance without removing its configuration. |
| `port` | int | `0` (auto) | Preferred control port (`1..65535`). Fails if excluded, reserved, or already listening. |
| `port_range` | range | Global `port_range` | Per-instance override for dynamic port allocation. |
| `app_bin` | string | Auto-resolved from `app_bin_candidates` / `app_bin` | Override path/command for the desktop app binary (`~`/`~\` and `%VAR%` expanded). |
| `cli_bin` | string | Auto-resolved from `cli_bin_candidates` | Override path/command for the MCP CLI binary (`~`/`~\` and `%VAR%` expanded). |
| `control_args` | `[]string` | Registry `control_args` | Override base arguments passed to `app_bin`. |
| `mcp_args` | `[]string` | Registry `mcp_args` | Override base arguments passed to `cli_bin`. |
| `extra_app_args` | `[]string` | `[]` | Additional arguments appended to `control_args`. |
| `extra_mcp_args` | `[]string` | `[]` | Additional arguments appended to `mcp_args`. |
| `allow_paths` | `*[]string` | `[workspace]` if supported | Paths passed as `--allow-path <dir>` (when `supports_allow_path` is true). Set `[]` explicitly to pass none. |
| `read_roots` | `[]string` | `[]` | Read root directories passed via the app's `app_read_root_flag` or `mcp_read_root_flag`. |
| `write_roots` | `[]string` | `[]` | Write root directories passed via the app's `app_write_root_flag` or `mcp_write_root_flag`. |
| `env` | `map[string]string` | `{}` | Extra environment variables passed to both the launched app and generated MCP server entry. |
| `token` | string | Auto-generated if `token_env` set | Explicit control token (if omitted and `token_env` is set, a 64-char random hex token is generated). |

### Argument Template Placeholders

`control_args` and `mcp_args` support template substitution:

- `{{port}}` — allocated TCP control port
- `{{workspace}}` — resolved absolute workspace path
- `{{token}}` — resolved or generated control token
- `{{name}}` — instance name

## Built-in ArtCraft Apps

All 11 built-in definitions from [`internal/registry/registry.go`](internal/registry/registry.go) (paths shown in the table are the **macOS** defaults; on **Linux** and **Windows**, `artcraft-scheduler` automatically probes OS-specific `app_bin_candidates` and `cli_bin_candidates`—such as `~/.local/`, `/opt/`, `/usr/local/bin/`, `/usr/bin/` on Linux and `%LOCALAPPDATA%\Programs\`, `%LOCALAPPDATA%\ArtCraft\`, `%ProgramFiles%\`, `%USERPROFILE%\.local\` on Windows—plus `PATH`, and any app can be overridden via `app_bin` / `cli_bin` / `app_bin_candidates`):

| Name | Display Name | App Binary | Primary CLI Candidates | Control Args / Env | MCP Args | Path / Root Flags |
| --- | --- | --- | --- | --- | --- | --- |
| `solidcraft` | SolidCraft | `/Applications/SolidCraft.app/Contents/MacOS/SolidCraft` | `/Applications/SolidCraft.app/Contents/MacOS/solidcraft-cli`, `/usr/local/bin/solidcraft-cli`, `solidcraft-cli` | `--control {{port}}` | `mcp --connect 127.0.0.1:{{port}}` | `--allow-path` (MCP) |
| `deckcraft` | DeckCraft | `/Applications/DeckCraft.app/Contents/MacOS/DeckCraft` | `~/.local/deckcraft/deckcraft-cli`, `~/.local/bin/deckcraft-cli`, `deckcraft-cli` | `--control {{port}}` (`DECKCRAFT_CONTROL_PORT`) | `mcp --connect 127.0.0.1:{{port}}` | — |
| `designcraft` | DesignCraft | `/Applications/DesignCraft.app/Contents/MacOS/DesignCraft` | `/Applications/DesignCraft.app/Contents/MacOS/designcraft-cli`, `designcraft-cli` | `--control {{port}}` (`DESIGNCRAFT_CONTROL_PORT`) | `mcp --connect 127.0.0.1:{{port}}` | — |
| `effectcraft` | EffectCraft | `/Applications/EffectCraft.app/Contents/MacOS/EffectCraft` | `~/.local/effectcraft/effectcraft-cli`, `~/.local/bin/effectcraft-cli`, `effectcraft-cli` | `--control {{port}}` (`EFFECTCRAFT_CONTROL_PORT`) | `mcp --bridge 127.0.0.1:{{port}}` | `--automation-read-root` / `--automation-write-root` (MCP) |
| `figcraft` | FigCraft | `/Applications/FigCraft.app/Contents/MacOS/FigCraft` | `~/.local/figcraft/figcraft-cli`, `~/.local/bin/figcraft-cli`, `figcraft-cli` | `--control {{port}}` | `mcp --attach 127.0.0.1:{{port}}` | `--automation-read-root` / `--automation-write-root` (App) |
| `filmcraft` | FilmCraft | `/Applications/FilmCraft.app/Contents/MacOS/FilmCraft` | `~/.local/filmcraft/filmcraft-cli`, `~/.local/bin/filmcraft-cli`, `filmcraft-cli` | `--control {{port}}` (`FILMCRAFT_CONTROL_PORT`, `FILMCRAFT_CONTROL_TOKEN`) | `--bridge 127.0.0.1:{{port}} mcp` | — |
| `vectorcraft` | VectorCraft | `/Applications/VectorCraft.app/Contents/MacOS/VectorCraft` | `~/.local/vectorcraft/vectorcraft-cli`, `~/.local/bin/vectorcraft-cli`, `vectorcraft-cli` | `--control {{port}}` (`VECTORCRAFT_CONTROL_PORT`) | `mcp --connect 127.0.0.1:{{port}}` | `--automation-read-root` / `--automation-write-root` (App) |
| `cadcraft` | CADCraft | `/Applications/CADCraft.app/Contents/MacOS/CADCraft` | `cadcraft-cli` | `--control {{port}}` (`CADCRAFT_CONTROL_PORT`) | — | Control port only (no default CLI installed) |
| `soundcraft` | SoundCraft | `/Applications/SoundCraft.app/Contents/MacOS/SoundCraft` | `soundcraft-cli` | `--control {{port}}` (`SOUNDCRAFT_CONTROL_PORT`) | — | Control port only (no default CLI / MCP server) |
| `anicraft` | AniCraft | `/Applications/AniCraft.app/Contents/MacOS/AniCraft` | `/Applications/AniCraft.app/Contents/MacOS/anicraft-cli`, `anicraft-cli` | None (`supports_control: false`) | `mcp` | Headless stdio MCP only |
| `craft-anything` | Craft Anything | `/Applications/Craft Anything.app/Contents/MacOS/craft-anything` | `/Applications/Craft Anything.app/Contents/MacOS/craft-anything-cli`, `craft-anything-cli` | None (`supports_control: false`) | `mcp` | Headless stdio MCP only |

Notes:
- **SolidCraft** auto-reads `~/Library/Application Support/SolidCraft/control/<PORT>.token` on the same machine.
- **FilmCraft** requires `FILMCRAFT_CONTROL_TOKEN` (64 hex chars), which `artcraft-scheduler` automatically generates and passes to both `FilmCraft` and its MCP entry unless `token` is explicitly set.
