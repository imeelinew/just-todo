# pace

An agent-native, pure-display live TUI task HUD.

`pace` gives coding agents a single global working-memory board organized as `Profile -> Project -> Todos` (`todo`, `doing`, `blocked`, `done`). State lives in `~/.pace/state.json`—no background daemon, atomic `flock`-guarded writes, and 0% idle CPU in the TUI via `fsnotify`.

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

Write commands emit a single-line summary by default to keep agent tool output token-light. Pass `-v` (`--verbose`) for the full project snapshot.

```sh
# Open the live HUD in a Rex split pane (idempotent, keeps focus on the agent pane)
pace open
pace open --split=below --ratio=30

# Plan a project and bind the enclosing git root so parallel repos stay isolated
pace plan work/api --start --bind "Audit auth flow" "Add rate limits" "Run tests"

# Seed or replace mixed-state progress in one atomic call
pace plan work/api --replace --bind \
  "[x] Audit auth flow" \
  "[~] Add rate limits" \
  "[!] Waiting on Redis creds" \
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

Target resolution order: explicit `profile/project` (or `-p`), `PACE_PROJECT`, longest-matching directory binding from `--bind`, then the last active project. `--bind` resolves to the nearest ancestor `.git` root when inside a repository.

## TUI Modes & Keys

Run `pace` with no arguments to open the read-only live HUD. It adapts automatically between a compact single-pane layout (`< 80` cols) and a sidebar + task list layout (`>= 80` cols).

### Follow Modes

- `● LOCAL` — Locked to the current working directory's bound project (or `PACE_PROJECT`). Ignores updates from agents working in other repos.
- `● LIVE` — Follows the latest agent update across all profiles and projects.
- `○ PINNED` — Fixed on a manually browsed profile/project.

### Keys

| Key | Action |
| --- | --- |
| `tab` / `shift+tab` | Switch profile |
| `1`–`9` | Jump to profile by index |
| `h` / `l`, `←` / `→`, `[` / `]` | Switch project |
| `j` / `k`, `↑` / `↓`, mouse wheel | Scroll list (2 lines per wheel tick) |
| `ctrl+u` / `ctrl+d`, `pgup` / `pgdn` | Half-page scroll |
| `g` / `G` | Jump to top / bottom |
| `f` | Cycle follow mode (`LOCAL` / `LIVE` / `PINNED`) |
| `c` | Expand or collapse completed items |
| `q` / `ctrl+c` | Quit |

## MCP Server

`pace mcp` runs a stdio JSON-RPC 2.0 MCP server exposing four tools:

- `pace_status` — Inspect all profiles/projects or a specific `profile/project`.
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

- `~/.pace/state.json` — Global JSON state (updated atomically via temp file + rename under `~/.pace/state.lock`).
- `PACE_HOME` — Override the state directory (default `~/.pace`).
- `PACE_PROJECT` — Default `profile/project` target for CLI commands, MCP calls, and TUI `LOCAL` mode.
