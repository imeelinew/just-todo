package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/imeelinew/pace/internal/rex"
	"github.com/imeelinew/pace/internal/skill"
	"github.com/imeelinew/pace/internal/store"
)

const Version = "0.3.0"

type parsedArgs struct {
	flags map[string]string
	bools map[string]bool
	pos   []string
}

func parseFlexibleArgs(args []string, valueFlags map[string]bool) (*parsedArgs, error) {
	pa := &parsedArgs{
		flags: map[string]string{},
		bools: map[string]bool{},
		pos:   []string{},
	}
	afterDashDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if afterDashDash {
			pa.pos = append(pa.pos, arg)
			continue
		}
		if arg == "--" {
			afterDashDash = true
			continue
		}
		if strings.HasPrefix(arg, "--") && len(arg) > 2 {
			body := arg[2:]
			if eq := strings.IndexByte(body, '='); eq >= 0 {
				name := body[:eq]
				val := body[eq+1:]
				if valueFlags[name] {
					pa.flags[name] = val
				} else {
					pa.bools[name] = val != "false" && val != "0"
				}
				continue
			}
			if valueFlags[body] {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("flag --%s requires a value", body)
				}
				i++
				pa.flags[body] = args[i]
			} else {
				pa.bools[body] = true
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) == 2 {
			name := arg[1:]
			if valueFlags[name] {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("flag -%s requires a value", name)
				}
				i++
				pa.flags[name] = args[i]
			} else {
				pa.bools[name] = true
			}
			continue
		}
		pa.pos = append(pa.pos, arg)
	}
	return pa, nil
}

func (p *parsedArgs) flagVal(names ...string) string {
	for _, n := range names {
		if v, ok := p.flags[n]; ok {
			return v
		}
	}
	return ""
}

func (p *parsedArgs) hasBool(names ...string) bool {
	for _, n := range names {
		if p.bools[n] {
			return true
		}
	}
	return false
}

func targetFlags() map[string]bool {
	return map[string]bool{
		"t":       true,
		"track":   true,
		"p":       true,
		"project": true,
	}
}

func (p *parsedArgs) targetFlag() string {
	return p.flagVal("t", "track", "p", "project")
}

func printWriteOutput(w io.Writer, st *store.State, proj, track string, verbose bool) {
	if verbose {
		fmt.Fprint(w, st.FormatCompact(proj, track))
		return
	}
	fmt.Fprint(w, st.FormatOneLine(proj, track))
}

func Run(st *store.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHelp(stdout)
		return 0
	}
	cmd := args[0]
	rest := args[1:]

	var err error
	switch cmd {
	case "help", "-h", "--help":
		printHelp(stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "pace %s\n", Version)
		return 0
	case "open":
		err = cmdOpen(rest, stdout)
	case "use":
		err = cmdUse(st, rest, stdout)
	case "plan":
		err = cmdPlan(st, rest, stdout)
	case "add":
		err = cmdAdd(st, rest, stdout)
	case "doing", "start":
		err = cmdSetStatus(st, rest, store.StatusDoing, stdout)
	case "block", "blocked":
		err = cmdBlock(st, rest, stdout)
	case "done", "finish":
		err = cmdSetStatus(st, rest, store.StatusDone, stdout)
	case "todo", "reset":
		err = cmdSetStatus(st, rest, store.StatusTodo, stdout)
	case "next":
		err = cmdNext(st, rest, stdout)
	case "rename":
		err = cmdRename(st, rest, stdout)
	case "rm", "del":
		err = cmdRemove(st, rest, stdout)
	case "clear":
		err = cmdClear(st, rest, stdout)
	case "rm-track":
		err = cmdRemoveTrack(st, rest, stdout)
	case "rm-project":
		err = cmdRemoveProject(st, rest, stdout)
	case "status":
		err = cmdStatus(st, rest, stdout)
	case "ls", "list":
		err = cmdList(st, rest, stdout)
	case "skill":
		err = cmdSkill(rest, stdout)
	default:
		err = fmt.Errorf("unknown command %q (run `pace help`)", cmd)
	}

	if err != nil {
		fmt.Fprintf(stderr, "pace: %v\n", err)
		return 1
	}
	return 0
}

func currentCwd() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func envTarget() string {
	if v := strings.TrimSpace(os.Getenv("PACE_TRACK")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("PACE_PROJECT"))
}

func looksLikeTargetPair(s string) bool {
	if strings.ContainsAny(s, " \t\n") {
		return false
	}
	_, _, ok := store.ParseTargetPair(s)
	return ok
}

func parseSingleID(s string) (int, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if s == "" {
		return 0, false
	}
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseIDs(raw []string) ([]int, error) {
	ids := make([]int, 0, len(raw))
	for _, s := range raw {
		if strings.TrimSpace(s) == "" {
			continue
		}
		id, ok := parseSingleID(s)
		if !ok {
			return nil, fmt.Errorf("invalid todo id %q", s)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func cmdOpen(args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"split": true,
		"ratio": true,
	})
	if err != nil {
		return err
	}
	opts := rex.OpenOptions{
		Direction: pa.flagVal("split"),
		Focus:     pa.hasBool("focus"),
	}
	if r := pa.flagVal("ratio"); r != "" {
		v, err := strconv.Atoi(r)
		if err != nil {
			return fmt.Errorf("invalid --ratio %q", r)
		}
		opts.Ratio = v
	}
	res, err := rex.OpenPane(opts)
	if err != nil {
		return err
	}
	if pa.hasBool("json") {
		return writeJSON(stdout, res)
	}
	fmt.Fprintln(stdout, res.Message)
	return nil
}

func cmdUse(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pa.pos) == 0 {
		return errors.New("usage: pace use <project>/<track> [--bind] [-v]")
	}
	target := pa.pos[0]
	bind := pa.hasBool("bind", "b")
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	var proj, track, boundDir string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(target, "", cwd)
		if err != nil {
			return err
		}
		if _, _, err := s.EnsureTrack(proj, track); err != nil {
			return err
		}
		if bind && cwd != "" {
			boundDir, err = s.BindDir(cwd, proj, track)
			return err
		}
		s.RecordEvent(proj, track, 0, "use")
		return nil
	})
	if err != nil {
		return err
	}
	if boundDir != "" {
		fmt.Fprintf(stdout, "bound %s -> %s\n", boundDir, proj)
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdPlan(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: pace plan [project/track] \"[x] Done\" \"[~] Doing\" \"Next\" [--start] [--replace] [--bind] [--open] [-v]")
	}

	startFirst := pa.hasBool("start", "s")
	replace := pa.hasBool("replace", "r")
	bind := pa.hasBool("bind", "b")
	openHUD := pa.hasBool("open", "o")
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		if _, err := s.AddTodos(proj, track, pos, startFirst, replace); err != nil {
			return err
		}
		if bind && cwd != "" {
			if _, err := s.BindDir(cwd, proj, track); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if openHUD {
		_, _ = rex.OpenPane(rex.OpenOptions{})
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdAdd(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: pace add [project/track] \"Task title\" [--doing] [--bind] [-v]")
	}

	doing := pa.hasBool("doing", "start", "s")
	bind := pa.hasBool("bind", "b")
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		added, err := s.AddTodos(proj, track, pos, false, false)
		if err != nil {
			return err
		}
		if doing && len(added) > 0 {
			if _, _, err := s.SetStatus(proj, track, []int{added[0].ID}, store.StatusDoing, false); err != nil {
				return err
			}
		}
		if bind && cwd != "" {
			if _, err := s.BindDir(cwd, proj, track); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdBlock(st *store.Store, args []string, stdout io.Writer) error {
	vf := targetFlags()
	vf["reason"] = true
	vf["r"] = true
	pa, err := parseFlexibleArgs(args, vf)
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	reason := pa.flagVal("reason", "r")
	verbose := pa.hasBool("v", "verbose")
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}

	var ids []int
	var tail []string
	for i, tok := range pos {
		if id, ok := parseSingleID(tok); ok && len(tail) == 0 {
			ids = append(ids, id)
		} else {
			tail = pos[i:]
			break
		}
	}
	if len(ids) == 0 {
		return errors.New("usage: pace block <id...> [reason] [-t project/track] [-v]")
	}
	if reason == "" && len(tail) > 0 {
		reason = strings.Join(tail, " ")
	}

	cwd := currentCwd()
	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, err = s.BlockTodos(proj, track, ids, reason)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdSetStatus(st *store.Store, args []string, status store.Status, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	pos := pa.pos
	if explicit == "" && len(pos) >= 1 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	advanceNext := pa.hasBool("next", "n")
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	if len(pos) == 0 && status == store.StatusDone && advanceNext {
		return cmdNext(st, args, stdout)
	}
	if len(pos) == 0 {
		return fmt.Errorf("usage: pace %s <id...> [-t project/track] [-v]", status)
	}
	ids, err := parseIDs(pos)
	if err != nil {
		return err
	}

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, _, err = s.SetStatus(proj, track, ids, status, advanceNext)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdNext(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	if explicit == "" && len(pa.pos) > 0 && looksLikeTargetPair(pa.pos[0]) {
		explicit = pa.pos[0]
	}
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, _, err = s.AdvanceNext(proj, track)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdRename(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	verbose := pa.hasBool("v", "verbose")
	pos := pa.pos
	if explicit == "" && len(pos) >= 3 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) < 2 {
		return errors.New("usage: pace rename <id> \"New title\" [-t project/track] [-v]")
	}
	id, ok := parseSingleID(pos[0])
	if !ok {
		return fmt.Errorf("invalid todo id %q", pos[0])
	}
	newTitle := strings.Join(pos[1:], " ")
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, err = s.RenameTodo(proj, track, id, newTitle)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdRemove(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	verbose := pa.hasBool("v", "verbose")
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: pace rm <id...> [-t project/track] [-v]")
	}
	ids, err := parseIDs(pos)
	if err != nil {
		return err
	}
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, err = s.RemoveTodos(proj, track, ids)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdClear(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	if explicit == "" && len(pa.pos) > 0 && looksLikeTargetPair(pa.pos[0]) {
		explicit = pa.pos[0]
	}
	doneOnly := pa.hasBool("done", "d")
	verbose := pa.hasBool("v", "verbose")
	cwd := currentCwd()

	var proj, track string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		proj, track, err = s.ResolveTarget(explicit, envTarget(), cwd)
		if err != nil {
			return err
		}
		_, err = s.ClearTodos(proj, track, doneOnly)
		return err
	})
	if err != nil {
		return err
	}
	printWriteOutput(stdout, updated, proj, track, verbose)
	return nil
}

func cmdRemoveTrack(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pa.pos) == 0 {
		return errors.New("usage: pace rm-track <project>/<track>")
	}
	proj, track, ok := store.ParseTargetPair(pa.pos[0])
	if !ok {
		return fmt.Errorf("invalid target %q: expected <project>/<track>", pa.pos[0])
	}
	_, err = st.Update(func(s *store.State) error {
		return s.RemoveTrack(proj, track)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed track %s/%s\n", proj, track)
	return nil
}

func cmdRemoveProject(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pa.pos) == 0 {
		return errors.New("usage: pace rm-project <project>")
	}
	target := strings.TrimSpace(pa.pos[0])
	if proj, track, ok := store.ParseTargetPair(target); ok {
		_, err = st.Update(func(s *store.State) error {
			return s.RemoveTrack(proj, track)
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "removed track %s/%s\n", proj, track)
		return nil
	}
	_, err = st.Update(func(s *store.State) error {
		return s.RemoveProject(target)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed project %s\n", target)
	return nil
}

func cmdStatus(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, targetFlags())
	if err != nil {
		return err
	}
	explicit := pa.targetFlag()
	if explicit == "" && len(pa.pos) > 0 {
		explicit = pa.pos[0]
	}

	s, err := st.Load()
	if err != nil {
		return err
	}
	proj, track, err := s.ResolveTarget(explicit, envTarget(), currentCwd())
	if err != nil {
		return err
	}
	if pa.hasBool("json") {
		_, tr := s.FindTrack(proj, track)
		return writeJSON(stdout, map[string]any{
			"project": proj,
			"track":   track,
			"data":    tr,
		})
	}
	fmt.Fprint(stdout, s.FormatCompact(proj, track))
	return nil
}

func cmdList(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	s, err := st.Load()
	if err != nil {
		return err
	}
	if pa.hasBool("json") {
		return writeJSON(stdout, s)
	}
	if len(pa.pos) > 0 {
		filter := pa.pos[0]
		if proj, track, ok := store.ParseTargetPair(filter); ok {
			fmt.Fprint(stdout, s.FormatCompact(proj, track))
			return nil
		}
		proj := s.FindProject(filter)
		if proj == nil {
			return fmt.Errorf("project %q not found", filter)
		}
		printProjectSummary(stdout, *proj, s.ActiveProject, s.ActiveTrack)
		return nil
	}
	if len(s.Projects) == 0 {
		fmt.Fprintln(stdout, "(no projects yet — start with: pace plan kit/v1 --start \"First step\")")
		return nil
	}
	for i, proj := range s.Projects {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		printProjectSummary(stdout, proj, s.ActiveProject, s.ActiveTrack)
	}
	return nil
}

func printProjectSummary(w io.Writer, proj store.Project, activeProj, activeTrack string) {
	fmt.Fprintf(w, "%s/\n", proj.Name)
	if len(proj.Tracks) == 0 {
		fmt.Fprintln(w, "  (no tracks)")
		return
	}
	for _, tr := range proj.Tracks {
		doing, blocked, _, done := tr.Counts()
		total := len(tr.Todos)
		marker := " "
		if proj.Name == activeProj && tr.Name == activeTrack {
			marker = "*"
		}
		badge := ""
		if doing > 0 {
			for _, td := range tr.Todos {
				if td.Status == store.StatusDoing {
					badge = fmt.Sprintf("  ● #%d %s", td.ID, td.Title)
					break
				}
			}
		} else if blocked > 0 {
			for _, td := range tr.Todos {
				if td.Status == store.StatusBlocked {
					badge = fmt.Sprintf("  ▲ #%d %s", td.ID, td.Title)
					if td.Reason != "" {
						badge += " (" + td.Reason + ")"
					}
					break
				}
			}
		}
		fmt.Fprintf(w, " %s %-22s %d/%d%s\n", marker, tr.Name, done, total, badge)
	}
}

func cmdSkill(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "print" {
		fmt.Fprint(stdout, skill.SkillMarkdown)
		return nil
	}
	switch args[0] {
	case "install":
		pa, err := parseFlexibleArgs(args[1:], map[string]bool{"dir": true})
		if err != nil {
			return err
		}
		path, err := skill.Install(pa.flagVal("dir"))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Installed skill to %s\n\nRecommended snippet for your global agent rules (GEMINI.md / CLAUDE.md):\n\n%s\n", path, skill.GlobalRuleSnippet)
		return nil
	case "rule":
		fmt.Fprintln(stdout, skill.GlobalRuleSnippet)
		return nil
	default:
		return fmt.Errorf("usage: pace skill [install [--dir PATH] | print | rule]")
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, `pace — agent-native live task HUD (Project -> Track -> Todos)

Usage:
  pace                                           Open pure-display live TUI
  pace open [--split right|below] [--ratio 30]   Open HUD in a Rex pane (idempotent)

Agent Write Commands (1-line summary by default; pass -v for full list):
  pace plan [project/track] "[x] Done" "[~] Doing" "[!] Blocked" "Next"
            [--start] [--replace] [--bind] [--open] [-v]
  pace add  [project/track] "Task" [--doing] [--bind] [-v]
  pace next [-t project/track] [-v]              Finish current doing & start next todo
  pace doing <id...> [-t project/track] [-v]     Mark todo(s) in progress
  pace block <id...> [reason] [-t target] [-v]   Mark todo(s) blocked (optional reason)
  pace done  <id...> [--next] [-t target] [-v]   Mark todo(s) done
  pace todo  <id...> [-t project/track] [-v]     Reset todo(s) to pending
  pace rename <id> "New title" [-t target] [-v]  Rename a todo
  pace rm    <id...> [-t project/track] [-v]     Remove todo(s)
  pace clear [--done] [-t project/track] [-v]    Clear done or all todos
  pace use   <project>/<track> [--bind] [-v]     Set active track (bind git root to project)
  pace rm-track <project>/<track>                Delete a track
  pace rm-project <project>                      Delete a project

Read & Integration:
  pace status [-t project/track] [--json]        Full snapshot of active track
  pace ls [project[/track]] [--json]             List all projects & tracks
  pace skill install [--dir PATH]                Install global agent SKILL.md
  pace mcp                                       Start stdio MCP server
  pace version                                   Print version
`)
}
