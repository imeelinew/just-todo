# pace

An agent-native, pure-display live TUI task HUD.

`pace` gives coding agents a single global working-memory board organized as `Project -> Track -> Todos` (`todo`, `doing`, `blocked`, `done`). State lives in `~/.pace/state.json`—no background daemon, atomic `flock`-guarded writes, and 0% idle CPU in the TUI via `fsnotify`.

## Install

```sh
# Build and install to ~/.local/bin (override with PACE_INSTALL_DIR)
./install.sh

# Or install directly with Go
go install github.com/imeelinew/pace/cmd/pace@latest
```

Install the bundled agent skill (`~/.agents/skills/pace/SKILL.md` by default):

```sh
pace skill install
```

Run `pace skill rule` to print a short snippet for your global agent instructions (`CLAUDE.md` / `GEMINI.md`).

## Agent Usage

Write commands emit a single-line summary by default to keep agent tool output token-light. Pass `-v` (`--verbose`) for the full track snapshot.

```sh
# Open the live HUD in a Rex split pane (idempotent, keeps focus on the agent pane)
pace open
pace open --split=below --ratio=30

# Plan a track and bind the enclosing git root to the project
pace plan kit/settings-redesign --start --bind "Audit layout" "Rebuild sidebar" "Run tests"

# Seed or replace mixed-state progress in one atomic call
pace plan kit/release-0.7.0 --replace --bind \
  "[x] Audit layout" \
  "[~] Rebuild sidebar" \
  "[!] Waiting on notarization" \
  "Run tests"

# Advance: complete current doing item(s) and start the next todo
pace next

# Mark an item blocked with an optional ephemeral reason (clears when unblocked)
pace block 3 "Waiting for prod deploy"

# Add, update, or tidy items
pace add "Handle 429 retries" --doing
pace done 2 --next
pace doing 4
pace todo 3
pace rename 4 "Run integration tests"
pace rm 5
pace clear --done

# Inspect state (human-readable or JSON)
pace status
pace ls
pace status --json
```

Supported inline prefixes in `pace plan`: `[x]`/`[X]`/`✓` (done), `[~]`/`[>]`/`●` (doing), `[!]`/`▲` (blocked), `[ ]`/`○` (todo).

Target resolution order: explicit `project/track` (or `-t`), `PACE_TRACK` (or `PACE_PROJECT`), longest-matching directory binding from `--bind`, then the last active track. `--bind` resolves to the nearest ancestor `.git` root and binds it to the **project**, so parallel repos stay isolated while new tracks in the same repo auto-follow.

## TUI Modes & Keys

Run `pace` with no arguments to open the read-only live HUD. It adapts automatically between a compact single-pane layout (`< 80` cols) and a sidebar + task list layout (`>= 80` cols).

### Follow Modes

- `● LOCAL` — Locked to the current working directory's bound project (or `PACE_TRACK`/`PACE_PROJECT`). Follows active tracks inside this project and ignores updates from other repos.
- `● LIVE` — Follows the latest agent update across all projects and tracks.
- `○ PINNED` — Fixed on a manually browsed project/track.

### Keys

| Key | Action |
| --- | --- |
| `tab` / `shift+tab` | Switch project |
| `1`–`9` | Jump to project by index |
| `h` / `l`, `←` / `→`, `[` / `]` | Switch track |
| `j` / `k`, `↑` / `↓`, mouse wheel | Scroll list (2 lines per wheel tick) |
| `ctrl+u` / `ctrl+d`, `pgup` / `pgdn` | Half-page scroll |
| `g` / `G` | Jump to top / bottom |
| `f` | Cycle follow mode (`LOCAL` / `LIVE` / `PINNED`) |
| `c` | Expand or collapse completed items |
| `q` / `ctrl+c` | Quit |

## MCP Server

`pace mcp` runs a stdio JSON-RPC 2.0 MCP server exposing four tools:

- `pace_status` — Inspect all projects/tracks or a specific `project/track`.
- `pace_plan` — Bulk-add or replace todos (supports inline status prefixes and `start_first`).
- `pace_update` — Run `next`, `add`, `doing`, `block`, `done`, `todo`, `rename`, `rm`, or `clear_done`.
- `pace_open` — Idempotently open the `pace` HUD in a Rex pane.

Example MCP client config:

```json
{
  "mcpServers": {
    "pace": {
      "command": "pace",
      "args": ["mcp"]
    }
  }
}
```

## Storage & Environment

- `~/.pace/state.json` — Global JSON state (v2, auto-migrates v1 files transparently; updated atomically via temp file + rename under `~/.pace/state.lock`).
- `PACE_HOME` — Override the state directory (default `~/.pace`).
- `PACE_TRACK` / `PACE_PROJECT` — Default `project/track` (or `project`) target for CLI commands, MCP calls, and TUI `LOCAL` mode.
