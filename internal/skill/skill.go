package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const SkillName = "pace"

const SkillMarkdown = `---
name: pace
description: Keep the live pace HUD updated during multi-step or long-running work so the user can always see what was done, what is happening now, what is blocked, and what comes next. Use proactively at task start, on every milestone transition, when scope changes, and before finishing.
---

# pace — Agent Working Memory HUD

` + "`pace`" + ` is a global, pure-display TUI task HUD stored at ` + "`~/.pace/state.json`" + ` organized as ` + "`Profile -> Project -> Todos`" + ` (` + "`todo`" + ` / ` + "`doing`" + ` / ` + "`blocked`" + ` / ` + "`done`" + `).
The user watches it in a Rex pane while you work. All write commands print a 1-line summary by default (pass ` + "`-v`" + ` for the full list).

## Operating Rules (Do Not Skip)

1. **Start of any multi-step task**:
   - Open the HUD pane (idempotent, preserves focus; use ` + "`--split=below`" + ` if a right pane already exists):
     ` + "```sh" + `
     pace open
     ` + "```" + `
   - Lay out the plan in one atomic call and bind the repo root (` + "`--bind`" + ` automatically binds the enclosing git root so parallel agents in different repos stay isolated):
     ` + "```sh" + `
     pace plan <profile>/<project> --start --bind "Step 1" "Step 2" "Step 3"
     ` + "```" + `
   - Joining mid-project? Use inline status prefixes in one shot (no flicker):
     ` + "```sh" + `
     pace plan <profile>/<project> --replace --bind "[x] Already done" "[~] Working now" "[!] Waiting externally" "Next step"
     ` + "```" + `

2. **Every milestone transition** (1 ultra-short command):
   - Finished the active ` + "`doing`" + ` item and moving to the next ` + "`todo`" + `:
     ` + "```sh" + `
     pace next
     ` + "```" + `
   - Waiting on an external person/approval/deploy (amber ` + "`BLOCKED`" + ` badge; reason clears automatically once unblocked):
     ` + "```sh" + `
     pace block 4 "Waiting for prod deploy"
     ` + "```" + `
   - Or mark specific IDs explicitly: ` + "`pace done 2 --next`" + `, ` + "`pace doing 4`" + `.

3. **When scope changes or new work surfaces**:
   - Immediately add it: ` + "`pace add \"Fix edge case\"`" + `.

4. **After context compaction or resuming a long session**:
   - Run ` + "`pace status`" + ` to instantly recall what is done, doing, blocked, and next.

5. **Before your final response**:
   - Ensure every completed task is marked ` + "`done`" + ` (` + "`pace next`" + ` or ` + "`pace done <id>`" + `). Never leave finished work stuck in ` + "`doing`" + `.

## Command Quick Reference

- ` + "`pace open [--split right|below] [--ratio 30]`" + ` — open live HUD in Rex (idempotent)
- ` + "`pace plan [profile/project] \"[x] Done\" \"[~] Doing\" \"[!] Blocked\" \"Next\" [--start] [--replace] [--bind]`" + `
- ` + "`pace next`" + ` — mark current ` + "`doing`" + ` done and start next ` + "`todo`" + `
- ` + "`pace block <id...> [reason]`" + ` — mark blocked with optional ephemeral reason
- ` + "`pace add [profile/project] \"title\" [--doing]`" + ` — add item(s)
- ` + "`pace doing <id...>`" + ` / ` + "`pace done <id...> [--next]`" + ` / ` + "`pace todo <id...>`" + ` — update status
- ` + "`pace rename <id> \"new title\"`" + ` / ` + "`pace rm <id...>`" + ` / ` + "`pace clear --done`" + ` — tidy items
- ` + "`pace use <profile>/<project> [--bind]`" + ` — switch active project & bind git root
- ` + "`pace status`" + ` / ` + "`pace ls [profile[/project]]`" + ` — full board snapshot

Keep titles short and concrete, matching the user's conversation language (e.g. Chinese when conversing in Chinese, English when conversing in English). No dates or notes. Keep profile and project slugs short and lowercase.
`

const GlobalRuleSnippet = `## Live Task Tracking (pace)
- For any multi-step or long-running task, use ` + "`pace`" + ` to track live progress (` + "`Profile -> Project -> Todos`" + `).
- At task start: run ` + "`pace open`" + ` (idempotent Rex HUD; pass ` + "`--split=below`" + ` if right pane is occupied) and ` + "`pace plan <profile>/<project> --start --bind ...`" + `.
- Write todo titles in the user's conversation language; update on every milestone (` + "`pace next`" + ` / ` + "`pace block`" + ` / ` + "`pace add`" + ` / ` + "`pace done`" + `) and mark all finished items ` + "`done`" + ` before concluding.`

func DefaultInstallDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agents", "skills", SkillName), nil
}

func Install(targetDir string) (string, error) {
	if strings.TrimSpace(targetDir) == "" {
		var err error
		targetDir, err = DefaultInstallDir()
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("create skill dir: %w", err)
	}
	path := filepath.Join(targetDir, "SKILL.md")
	if err := os.WriteFile(path, []byte(SkillMarkdown), 0o644); err != nil {
		return "", fmt.Errorf("write skill file: %w", err)
	}
	return path, nil
}
