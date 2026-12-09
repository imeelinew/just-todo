package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const SkillName = "just-todo"

const SkillMarkdown = `---
name: just-todo
description: Keep the live just-todo (jt) HUD updated during multi-step or long-running work so the user can always see what was done, what is happening now, what is blocked, and what comes next. Use proactively at task start, on every milestone transition, when scope changes, and before finishing.
---

# just-todo (` + "`jt`" + `) — Agent Working Memory HUD

` + "`jt`" + ` is a global, pure-display TUI todo board stored at ` + "`~/.just-todo/state.json`" + ` organized as ` + "`Profile -> Project -> Todos`" + ` (` + "`todo`" + ` / ` + "`doing`" + ` / ` + "`blocked`" + ` / ` + "`done`" + `).
The user watches it in a Rex pane while you work. All write commands print a 1-line summary by default (pass ` + "`-v`" + ` for the full list).

## Operating Rules (Do Not Skip)

1. **Start of any multi-step task**:
   - Open the HUD pane (idempotent, preserves focus; use ` + "`--split=below`" + ` if a right pane already exists):
     ` + "```sh" + `
     jt open
     ` + "```" + `
   - Lay out the plan in one atomic call and bind the repo root (` + "`--bind`" + ` automatically binds the enclosing git root so parallel agents in different repos stay isolated):
     ` + "```sh" + `
     jt plan <profile>/<project> --start --bind "Step 1" "Step 2" "Step 3"
     ` + "```" + `
   - Joining mid-project? Use inline status prefixes in one shot (no flicker):
     ` + "```sh" + `
     jt plan <profile>/<project> --replace --bind "[x] Already done" "[~] Working now" "[!] Waiting externally" "Next step"
     ` + "```" + `

2. **Every milestone transition** (1 ultra-short command):
   - Finished the active ` + "`doing`" + ` item and moving to the next ` + "`todo`" + `:
     ` + "```sh" + `
     jt next
     ` + "```" + `
   - Waiting on an external person/approval/deploy (amber ` + "`BLOCKED`" + ` badge; reason clears automatically once unblocked):
     ` + "```sh" + `
     jt block 4 "Waiting for prod deploy"
     ` + "```" + `
   - Or mark specific IDs explicitly: ` + "`jt done 2 --next`" + `, ` + "`jt doing 4`" + `.

3. **When scope changes or new work surfaces**:
   - Immediately add it: ` + "`jt add \"Fix edge case\"`" + `.

4. **After context compaction or resuming a long session**:
   - Run ` + "`jt status`" + ` to instantly recall what is done, doing, blocked, and next.

5. **Before your final response**:
   - Ensure every completed task is marked ` + "`done`" + ` (` + "`jt next`" + ` or ` + "`jt done <id>`" + `). Never leave finished work stuck in ` + "`doing`" + `.

## Command Quick Reference

- ` + "`jt open [--split right|below] [--ratio 30]`" + ` — open live HUD in Rex (idempotent)
- ` + "`jt plan [profile/project] \"[x] Done\" \"[~] Doing\" \"[!] Blocked\" \"Next\" [--start] [--replace] [--bind]`" + `
- ` + "`jt next`" + ` — mark current ` + "`doing`" + ` done and start next ` + "`todo`" + `
- ` + "`jt block <id...> [reason]`" + ` — mark blocked with optional ephemeral reason
- ` + "`jt add [profile/project] \"title\" [--doing]`" + ` — add item(s)
- ` + "`jt doing <id...>`" + ` / ` + "`jt done <id...> [--next]`" + ` / ` + "`jt todo <id...>`" + ` — update status
- ` + "`jt rename <id> \"new title\"`" + ` / ` + "`jt rm <id...>`" + ` / ` + "`jt clear --done`" + ` — tidy items
- ` + "`jt use <profile>/<project> [--bind]`" + ` — switch active project & bind git root
- ` + "`jt status`" + ` / ` + "`jt ls [profile[/project]]`" + ` — full board snapshot

Keep titles short and concrete, matching the user's conversation language (e.g. Chinese when conversing in Chinese, English when conversing in English). No dates or notes. Keep profile and project slugs short and lowercase.
`

const GlobalRuleSnippet = `## Live Task Tracking (just-todo)
- For any multi-step or long-running task, use ` + "`jt`" + ` to track live progress (` + "`Profile -> Project -> Todos`" + `).
- At task start: run ` + "`jt open`" + ` (idempotent Rex HUD; pass ` + "`--split=below`" + ` if right pane is occupied) and ` + "`jt plan <profile>/<project> --start --bind ...`" + `.
- Write todo titles in the user's conversation language; update on every milestone (` + "`jt next`" + ` / ` + "`jt block`" + ` / ` + "`jt add`" + ` / ` + "`jt done`" + `) and mark all finished items ` + "`done`" + ` before concluding.`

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
