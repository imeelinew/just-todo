package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/imeelinew/just-todo/internal/rex"
	"github.com/imeelinew/just-todo/internal/skill"
	"github.com/imeelinew/just-todo/internal/store"
)

const Version = "0.1.0"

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
		fmt.Fprintf(stdout, "jt %s\n", Version)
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
	case "rm-project":
		err = cmdRemoveProject(st, rest, stdout)
	case "rm-profile":
		err = cmdRemoveProfile(st, rest, stdout)
	case "status":
		err = cmdStatus(st, rest, stdout)
	case "ls", "list":
		err = cmdList(st, rest, stdout)
	case "skill":
		err = cmdSkill(rest, stdout)
	default:
		err = fmt.Errorf("unknown command %q (run `jt help`)", cmd)
	}

	if err != nil {
		fmt.Fprintf(stderr, "jt: %v\n", err)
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

func envProject() string {
	return strings.TrimSpace(os.Getenv("JT_PROJECT"))
}

func looksLikeTargetPair(s string) bool {
	if strings.ContainsAny(s, " \t\n") {
		return false
	}
	_, _, ok := store.ParseTargetPair(s)
	return ok
}

func parseIDs(raw []string) ([]int, error) {
	ids := make([]int, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimPrefix(strings.TrimSpace(s), "#")
		if s == "" {
			continue
		}
		id, err := strconv.Atoi(s)
		if err != nil || id <= 0 {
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
		return errors.New("usage: jt use <profile>/<project> [--bind]")
	}
	target := pa.pos[0]
	bind := pa.hasBool("bind", "b")
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(target, "", cwd)
		if err != nil {
			return err
		}
		if _, _, err := s.EnsureProject(prof, proj); err != nil {
			return err
		}
		if bind && cwd != "" {
			return s.BindDir(cwd, prof, proj)
		}
		s.RecordEvent(prof, proj, 0, "use")
		return nil
	})
	if err != nil {
		return err
	}
	if bind && cwd != "" {
		fmt.Fprintf(stdout, "bound %s -> %s/%s\n", cwd, prof, proj)
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdPlan(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: jt plan [profile/project] \"Step 1\" \"Step 2\" ... [--start] [--replace] [--bind] [--open]")
	}

	startFirst := pa.hasBool("start", "s")
	replace := pa.hasBool("replace", "r")
	bind := pa.hasBool("bind", "b")
	openHUD := pa.hasBool("open", "o")
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		if _, err := s.AddTodos(prof, proj, pos, startFirst, replace); err != nil {
			return err
		}
		if bind && cwd != "" {
			if err := s.BindDir(cwd, prof, proj); err != nil {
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
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdAdd(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: jt add [profile/project] \"Task title\" [--doing] [--bind]")
	}

	doing := pa.hasBool("doing", "start", "s")
	bind := pa.hasBool("bind", "b")
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		added, err := s.AddTodos(prof, proj, pos, false, false)
		if err != nil {
			return err
		}
		if doing && len(added) > 0 {
			if _, _, err := s.SetStatus(prof, proj, []int{added[0].ID}, store.StatusDoing, false); err != nil {
				return err
			}
		}
		if bind && cwd != "" {
			if err := s.BindDir(cwd, prof, proj); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdSetStatus(st *store.Store, args []string, status store.Status, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	pos := pa.pos
	if explicit == "" && len(pos) >= 1 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	advanceNext := pa.hasBool("next", "n")
	cwd := currentCwd()

	if len(pos) == 0 && status == store.StatusDone && advanceNext {
		return cmdNext(st, args, stdout)
	}
	if len(pos) == 0 {
		return fmt.Errorf("usage: jt %s <id...> [-p profile/project]", status)
	}
	ids, err := parseIDs(pos)
	if err != nil {
		return err
	}

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		_, _, err = s.SetStatus(prof, proj, ids, status, advanceNext)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdNext(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	if explicit == "" && len(pa.pos) > 0 && looksLikeTargetPair(pa.pos[0]) {
		explicit = pa.pos[0]
	}
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		_, _, err = s.AdvanceNext(prof, proj)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdRename(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	pos := pa.pos
	if explicit == "" && len(pos) >= 3 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) < 2 {
		return errors.New("usage: jt rename <id> \"New title\" [-p profile/project]")
	}
	ids, err := parseIDs([]string{pos[0]})
	if err != nil || len(ids) != 1 {
		return fmt.Errorf("invalid todo id %q", pos[0])
	}
	newTitle := strings.Join(pos[1:], " ")
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		_, err = s.RenameTodo(prof, proj, ids[0], newTitle)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdRemove(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	pos := pa.pos
	if explicit == "" && len(pos) >= 2 && looksLikeTargetPair(pos[0]) {
		explicit = pos[0]
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errors.New("usage: jt rm <id...> [-p profile/project]")
	}
	ids, err := parseIDs(pos)
	if err != nil {
		return err
	}
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		_, err = s.RemoveTodos(prof, proj, ids)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdClear(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	if explicit == "" && len(pa.pos) > 0 && looksLikeTargetPair(pa.pos[0]) {
		explicit = pa.pos[0]
	}
	doneOnly := pa.hasBool("done", "d")
	cwd := currentCwd()

	var prof, proj string
	updated, err := st.Update(func(s *store.State) error {
		var err error
		prof, proj, err = s.ResolveTarget(explicit, envProject(), cwd)
		if err != nil {
			return err
		}
		_, err = s.ClearTodos(prof, proj, doneOnly)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, updated.FormatCompact(prof, proj))
	return nil
}

func cmdRemoveProject(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pa.pos) == 0 {
		return errors.New("usage: jt rm-project <profile>/<project>")
	}
	prof, proj, ok := store.ParseTargetPair(pa.pos[0])
	if !ok {
		return fmt.Errorf("invalid target %q: expected <profile>/<project>", pa.pos[0])
	}
	_, err = st.Update(func(s *store.State) error {
		return s.RemoveProject(prof, proj)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed project %s/%s\n", prof, proj)
	return nil
}

func cmdRemoveProfile(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pa.pos) == 0 {
		return errors.New("usage: jt rm-profile <profile>")
	}
	prof := strings.TrimSpace(pa.pos[0])
	_, err = st.Update(func(s *store.State) error {
		return s.RemoveProfile(prof)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed profile %s\n", prof)
	return nil
}

func cmdStatus(st *store.Store, args []string, stdout io.Writer) error {
	pa, err := parseFlexibleArgs(args, map[string]bool{
		"p":       true,
		"project": true,
	})
	if err != nil {
		return err
	}
	explicit := pa.flagVal("p", "project")
	if explicit == "" && len(pa.pos) > 0 {
		explicit = pa.pos[0]
	}

	s, err := st.Load()
	if err != nil {
		return err
	}
	prof, proj, err := s.ResolveTarget(explicit, envProject(), currentCwd())
	if err != nil {
		return err
	}
	if pa.hasBool("json") {
		_, p := s.FindProject(prof, proj)
		return writeJSON(stdout, map[string]any{
			"profile": prof,
			"project": proj,
			"data":    p,
		})
	}
	fmt.Fprint(stdout, s.FormatCompact(prof, proj))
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
		if prof, proj, ok := store.ParseTargetPair(filter); ok {
			fmt.Fprint(stdout, s.FormatCompact(prof, proj))
			return nil
		}
		prof := s.FindProfile(filter)
		if prof == nil {
			return fmt.Errorf("profile %q not found", filter)
		}
		printProfileSummary(stdout, *prof, s.ActiveProfile, s.ActiveProject)
		return nil
	}
	if len(s.Profiles) == 0 {
		fmt.Fprintln(stdout, "(no profiles yet — start with: jt plan personal/app --start \"First task\")")
		return nil
	}
	for i, prof := range s.Profiles {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		printProfileSummary(stdout, prof, s.ActiveProfile, s.ActiveProject)
	}
	return nil
}

func printProfileSummary(w io.Writer, prof store.Profile, activeProf, activeProj string) {
	fmt.Fprintf(w, "%s/\n", prof.Name)
	if len(prof.Projects) == 0 {
		fmt.Fprintln(w, "  (no projects)")
		return
	}
	for _, proj := range prof.Projects {
		doing, _, done := proj.Counts()
		total := len(proj.Todos)
		marker := " "
		if prof.Name == activeProf && proj.Name == activeProj {
			marker = "*"
		}
		doingBadge := ""
		if doing > 0 {
			for _, td := range proj.Todos {
				if td.Status == store.StatusDoing {
					doingBadge = fmt.Sprintf("  ● #%d %s", td.ID, td.Title)
					break
				}
			}
		}
		fmt.Fprintf(w, " %s %-20s %d/%d%s\n", marker, proj.Name, done, total, doingBadge)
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
		return fmt.Errorf("usage: jt skill [install [--dir PATH] | print | rule]")
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, `just-todo (jt) — agent-native live todo HUD

Usage:
  jt                                           Open pure-display live TUI
  jt open [--ratio 30] [--split right]         Open HUD in a Rex side pane (idempotent)

Agent Write Commands:
  jt plan [profile/project] "A" "B" [--start] [--replace] [--bind] [--open]
  jt add  [profile/project] "Task"  [--doing] [--bind]
  jt next [-p profile/project]                 Finish current doing & start next todo
  jt doing <id...> [-p profile/project]        Mark todo(s) in progress
  jt done  <id...> [--next] [-p target]        Mark todo(s) done
  jt todo  <id...> [-p profile/project]        Reset todo(s) to pending
  jt rename <id> "New title" [-p target]       Rename a todo
  jt rm    <id...> [-p profile/project]        Remove todo(s)
  jt clear [--done] [-p profile/project]       Clear done or all todos
  jt use   <profile>/<project> [--bind]        Set active project (and bind cwd)
  jt rm-project <profile>/<project>            Delete a project
  jt rm-profile <profile>                      Delete a profile

Read & Integration:
  jt status [-p profile/project] [--json]      Compact snapshot of active project
  jt ls [profile[/project]] [--json]           List all profiles & projects
  jt skill install [--dir PATH]                Install global agent SKILL.md
  jt mcp                                       Start stdio MCP server
  jt version                                   Print version
`)
}
