package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const CurrentVersion = 1

type Status string

const (
	StatusTodo    Status = "todo"
	StatusDoing   Status = "doing"
	StatusBlocked Status = "blocked"
	StatusDone    Status = "done"
)

type Todo struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Status Status `json:"status"`
	Reason string `json:"reason,omitempty"` // ephemeral blocker reason; cleared on unblocking
}

type Project struct {
	Name      string `json:"name"`
	NextID    int    `json:"next_id"`
	UpdatedAt int64  `json:"updated_at"`
	Todos     []Todo `json:"todos"`
}

type Profile struct {
	Name     string    `json:"name"`
	Projects []Project `json:"projects"`
}

type Event struct {
	Seq     int64  `json:"seq"`
	Profile string `json:"profile"`
	Project string `json:"project"`
	TodoID  int    `json:"todo_id,omitempty"`
	Action  string `json:"action"`
	At      int64  `json:"at"`
}

type State struct {
	Version       int               `json:"version"`
	ActiveProfile string            `json:"active_profile,omitempty"`
	ActiveProject string            `json:"active_project,omitempty"`
	Bindings      map[string]string `json:"bindings,omitempty"`
	Profiles      []Profile         `json:"profiles"`
	LastEvent     *Event            `json:"last_event,omitempty"`
}

type Store struct {
	Dir       string
	StatePath string
	LockPath  string
}

func DefaultDir() (string, error) {
	if env := strings.TrimSpace(os.Getenv("JUST_TODO_HOME")); env != "" {
		return filepath.Clean(env), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".just-todo"), nil
}

func Open(dir string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return &Store{
		Dir:       dir,
		StatePath: filepath.Join(dir, "state.json"),
		LockPath:  filepath.Join(dir, "state.lock"),
	}, nil
}

func NewEmptyState() *State {
	return &State{
		Version:  CurrentVersion,
		Bindings: map[string]string{},
		Profiles: []Profile{},
	}
}

func (s *Store) EnsureDir() error {
	return os.MkdirAll(s.Dir, 0o755)
}

func (s *Store) lock(exclusive bool) (*os.File, error) {
	if err := s.EnsureDir(); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}
	f, err := os.OpenFile(s.LockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("flock: %w", err)
	}
	return f, nil
}

func unlock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func (s *Store) readUnlocked() (*State, error) {
	data, err := os.ReadFile(s.StatePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewEmptyState(), nil
		}
		return nil, fmt.Errorf("read state: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return NewEmptyState(), nil
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse state json: %w", err)
	}
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	if st.Bindings == nil {
		st.Bindings = map[string]string{}
	}
	if st.Profiles == nil {
		st.Profiles = []Profile{}
	}
	for i := range st.Profiles {
		if st.Profiles[i].Projects == nil {
			st.Profiles[i].Projects = []Project{}
		}
		for j := range st.Profiles[i].Projects {
			if st.Profiles[i].Projects[j].Todos == nil {
				st.Profiles[i].Projects[j].Todos = []Todo{}
			}
			if st.Profiles[i].Projects[j].NextID <= 0 {
				maxID := 0
				for _, td := range st.Profiles[i].Projects[j].Todos {
					if td.ID > maxID {
						maxID = td.ID
					}
				}
				st.Profiles[i].Projects[j].NextID = maxID + 1
			}
		}
	}
	return &st, nil
}

func (s *Store) writeUnlocked(st *State) error {
	st.Version = CurrentVersion
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(s.Dir, ".state.json.tmp.*")
	if err != nil {
		return fmt.Errorf("create temp state: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("chmod temp state: %w", err)
	}
	if err := os.Rename(tmpPath, s.StatePath); err != nil {
		return fmt.Errorf("rename temp state: %w", err)
	}
	cleanup = false
	return nil
}

func (s *Store) Load() (*State, error) {
	lf, err := s.lock(false)
	if err != nil {
		return nil, err
	}
	defer unlock(lf)
	return s.readUnlocked()
}

func (s *Store) Update(fn func(*State) error) (*State, error) {
	lf, err := s.lock(true)
	if err != nil {
		return nil, err
	}
	defer unlock(lf)

	st, err := s.readUnlocked()
	if err != nil {
		return nil, err
	}
	if err := fn(st); err != nil {
		return nil, err
	}
	if err := s.writeUnlocked(st); err != nil {
		return nil, err
	}
	return st, nil
}

func NormalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("name cannot be empty")
	}
	if strings.Contains(name, "/") {
		return "", fmt.Errorf("name %q cannot contain '/'", name)
	}
	return name, nil
}

func ParseTargetPair(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	parts := strings.SplitN(raw, "/", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	p := strings.TrimSpace(parts[0])
	pr := strings.TrimSpace(parts[1])
	if p == "" || pr == "" || strings.Contains(pr, "/") {
		return "", "", false
	}
	return p, pr, true
}

// ParsePlanEntry extracts an optional status prefix from a todo string.
// Supported prefixes: [x]/[X]/✓ (done), [~]/[>]/● (doing), [!]/▲ (blocked), [ ]/○ (todo).
func ParsePlanEntry(raw string) (title string, status Status) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", StatusTodo
	}
	prefixes := []struct {
		p      string
		status Status
	}{
		{"[x] ", StatusDone},
		{"[X] ", StatusDone},
		{"✓ ", StatusDone},
		{"[~] ", StatusDoing},
		{"[>] ", StatusDoing},
		{"● ", StatusDoing},
		{"[!] ", StatusBlocked},
		{"▲ ", StatusBlocked},
		{"[ ] ", StatusTodo},
		{"○ ", StatusTodo},
	}
	for _, item := range prefixes {
		if strings.HasPrefix(s, item.p) {
			rest := strings.TrimSpace(strings.TrimPrefix(s, item.p))
			if rest != "" {
				return rest, item.status
			}
		}
	}
	return s, StatusTodo
}

// FindGitRoot walks upward from dir to locate the nearest ancestor containing .git.
func FindGitRoot(dir string) string {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func (st *State) LookupBinding(cwd string) (string, string, bool) {
	if cwd == "" || len(st.Bindings) == 0 {
		return "", "", false
	}
	cleanCwd := filepath.Clean(cwd)
	bestLen := -1
	bestTarget := ""
	for dir, target := range st.Bindings {
		cleanDir := filepath.Clean(dir)
		if cleanCwd == cleanDir || strings.HasPrefix(cleanCwd, cleanDir+string(os.PathSeparator)) {
			if len(cleanDir) > bestLen {
				bestLen = len(cleanDir)
				bestTarget = target
			}
		}
	}
	if bestTarget == "" {
		return "", "", false
	}
	return ParseTargetPair(bestTarget)
}

func (st *State) ResolveTarget(explicit, envTarget, cwd string) (string, string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		if p, pr, ok := ParseTargetPair(explicit); ok {
			return p, pr, nil
		}
		if strings.Contains(explicit, "/") {
			return "", "", fmt.Errorf("invalid target %q: expected profile/project", explicit)
		}
		if bp, _, ok := st.LookupBinding(cwd); ok {
			return bp, explicit, nil
		}
		if st.ActiveProfile != "" {
			return st.ActiveProfile, explicit, nil
		}
		var matches []string
		for _, prof := range st.Profiles {
			for _, proj := range prof.Projects {
				if proj.Name == explicit {
					matches = append(matches, prof.Name)
				}
			}
		}
		if len(matches) == 1 {
			return matches[0], explicit, nil
		}
		return "default", explicit, nil
	}

	if envTarget = strings.TrimSpace(envTarget); envTarget != "" {
		if p, pr, ok := ParseTargetPair(envTarget); ok {
			return p, pr, nil
		}
		return "", "", fmt.Errorf("invalid JT_PROJECT %q: expected profile/project", envTarget)
	}

	if p, pr, ok := st.LookupBinding(cwd); ok {
		return p, pr, nil
	}

	if st.ActiveProfile != "" && st.ActiveProject != "" {
		return st.ActiveProfile, st.ActiveProject, nil
	}

	return "", "", errors.New("no active project; specify <profile>/<project> (e.g. jt plan work/app \"First task\") or run jt use <profile>/<project>")
}

func (st *State) FindProfile(name string) *Profile {
	for i := range st.Profiles {
		if st.Profiles[i].Name == name {
			return &st.Profiles[i]
		}
	}
	return nil
}

func (st *State) FindProject(profileName, projectName string) (*Profile, *Project) {
	prof := st.FindProfile(profileName)
	if prof == nil {
		return nil, nil
	}
	for i := range prof.Projects {
		if prof.Projects[i].Name == projectName {
			return prof, &prof.Projects[i]
		}
	}
	return prof, nil
}

func (st *State) EnsureProject(profileName, projectName string) (*Profile, *Project, error) {
	pName, err := NormalizeName(profileName)
	if err != nil {
		return nil, nil, fmt.Errorf("profile: %w", err)
	}
	prName, err := NormalizeName(projectName)
	if err != nil {
		return nil, nil, fmt.Errorf("project: %w", err)
	}

	profIdx := -1
	for i := range st.Profiles {
		if st.Profiles[i].Name == pName {
			profIdx = i
			break
		}
	}
	if profIdx == -1 {
		st.Profiles = append(st.Profiles, Profile{
			Name:     pName,
			Projects: []Project{},
		})
		profIdx = len(st.Profiles) - 1
	}

	prof := &st.Profiles[profIdx]
	projIdx := -1
	for i := range prof.Projects {
		if prof.Projects[i].Name == prName {
			projIdx = i
			break
		}
	}
	if projIdx == -1 {
		prof.Projects = append(prof.Projects, Project{
			Name:      prName,
			NextID:    1,
			UpdatedAt: nowMillis(),
			Todos:     []Todo{},
		})
		projIdx = len(prof.Projects) - 1
	}
	proj := &prof.Projects[projIdx]
	if proj.NextID <= 0 {
		proj.NextID = 1
	}
	return prof, proj, nil
}

func (st *State) RecordEvent(profileName, projectName string, todoID int, action string) {
	var seq int64 = 1
	if st.LastEvent != nil {
		seq = st.LastEvent.Seq + 1
	}
	now := nowMillis()
	st.ActiveProfile = profileName
	st.ActiveProject = projectName
	if _, proj := st.FindProject(profileName, projectName); proj != nil {
		proj.UpdatedAt = now
	}
	st.LastEvent = &Event{
		Seq:     seq,
		Profile: profileName,
		Project: projectName,
		TodoID:  todoID,
		Action:  action,
		At:      now,
	}
}

// BindDir binds dir (or its enclosing git root, if inside a git repo) to profile/project.
func (st *State) BindDir(dir, profileName, projectName string) (string, error) {
	if _, _, err := st.EnsureProject(profileName, projectName); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	bound := filepath.Clean(abs)
	if gitRoot := FindGitRoot(bound); gitRoot != "" {
		bound = gitRoot
	}
	if st.Bindings == nil {
		st.Bindings = map[string]string{}
	}
	st.Bindings[bound] = profileName + "/" + projectName
	st.RecordEvent(profileName, projectName, 0, "use")
	return bound, nil
}

func (st *State) AddTodos(profileName, projectName string, rawTitles []string, startFirst, replace bool) ([]Todo, error) {
	_, proj, err := st.EnsureProject(profileName, projectName)
	if err != nil {
		return nil, err
	}

	type parsedItem struct {
		title  string
		status Status
	}
	items := make([]parsedItem, 0, len(rawTitles))
	batchHasDoing := false
	for _, raw := range rawTitles {
		title, status := ParsePlanEntry(raw)
		if title == "" {
			continue
		}
		if status == StatusDoing {
			batchHasDoing = true
		}
		items = append(items, parsedItem{title: title, status: status})
	}
	if len(items) == 0 {
		return nil, errors.New("at least one non-empty todo title is required")
	}

	if replace {
		proj.Todos = []Todo{}
		proj.NextID = 1
	}

	hasDoing := batchHasDoing
	if !hasDoing {
		for _, td := range proj.Todos {
			if td.Status == StatusDoing {
				hasDoing = true
				break
			}
		}
	}

	added := make([]Todo, 0, len(items))
	focusID := 0
	for _, item := range items {
		status := item.status
		if startFirst && !hasDoing && status == StatusTodo {
			status = StatusDoing
			hasDoing = true
		}
		td := Todo{
			ID:     proj.NextID,
			Title:  item.title,
			Status: status,
		}
		proj.NextID++
		proj.Todos = append(proj.Todos, td)
		added = append(added, td)
		if focusID == 0 && status == StatusDoing {
			focusID = td.ID
		}
	}

	action := "add"
	if replace || len(added) > 1 {
		action = "plan"
	}
	if focusID == 0 {
		focusID = added[len(added)-1].ID
	}
	st.RecordEvent(profileName, projectName, focusID, action)
	return added, nil
}

func (st *State) SetStatus(profileName, projectName string, ids []int, status Status, advanceNext bool) ([]Todo, *Todo, error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return nil, nil, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	if len(ids) == 0 {
		return nil, nil, errors.New("at least one todo id is required")
	}

	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	var changed []Todo
	found := make(map[int]bool, len(ids))
	for i := range proj.Todos {
		if idSet[proj.Todos[i].ID] {
			proj.Todos[i].Status = status
			if status != StatusBlocked {
				proj.Todos[i].Reason = ""
			}
			changed = append(changed, proj.Todos[i])
			found[proj.Todos[i].ID] = true
		}
	}
	for _, id := range ids {
		if !found[id] {
			return nil, nil, fmt.Errorf("todo #%d not found in %s/%s", id, profileName, projectName)
		}
	}

	var promoted *Todo
	if status == StatusDone && advanceNext {
		hasDoing := false
		for _, td := range proj.Todos {
			if td.Status == StatusDoing {
				hasDoing = true
				break
			}
		}
		if !hasDoing {
			for i := range proj.Todos {
				if proj.Todos[i].Status == StatusTodo {
					proj.Todos[i].Status = StatusDoing
					proj.Todos[i].Reason = ""
					cp := proj.Todos[i]
					promoted = &cp
					break
				}
			}
		}
	}

	eventID := changed[len(changed)-1].ID
	if promoted != nil {
		eventID = promoted.ID
	}
	st.RecordEvent(profileName, projectName, eventID, string(status))
	return changed, promoted, nil
}

func (st *State) BlockTodos(profileName, projectName string, ids []int, reason string) ([]Todo, error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return nil, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	if len(ids) == 0 {
		return nil, errors.New("at least one todo id is required")
	}

	reason = strings.TrimSpace(reason)
	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	var changed []Todo
	found := make(map[int]bool, len(ids))
	for i := range proj.Todos {
		if idSet[proj.Todos[i].ID] {
			proj.Todos[i].Status = StatusBlocked
			proj.Todos[i].Reason = reason
			changed = append(changed, proj.Todos[i])
			found[proj.Todos[i].ID] = true
		}
	}
	for _, id := range ids {
		if !found[id] {
			return nil, fmt.Errorf("todo #%d not found in %s/%s", id, profileName, projectName)
		}
	}

	st.RecordEvent(profileName, projectName, changed[len(changed)-1].ID, string(StatusBlocked))
	return changed, nil
}

// AdvanceNext completes current doing item(s) (if any) and starts the next todo item.
func (st *State) AdvanceNext(profileName, projectName string) (completed []Todo, started *Todo, err error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return nil, nil, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}

	for i := range proj.Todos {
		if proj.Todos[i].Status == StatusDoing {
			proj.Todos[i].Status = StatusDone
			proj.Todos[i].Reason = ""
			completed = append(completed, proj.Todos[i])
		}
	}

	for i := range proj.Todos {
		if proj.Todos[i].Status == StatusTodo {
			proj.Todos[i].Status = StatusDoing
			proj.Todos[i].Reason = ""
			cp := proj.Todos[i]
			started = &cp
			break
		}
	}

	if len(completed) == 0 && started == nil {
		return nil, nil, nil
	}

	eventID := 0
	action := "done"
	if started != nil {
		eventID = started.ID
		action = "doing"
	} else if len(completed) > 0 {
		eventID = completed[len(completed)-1].ID
	}
	st.RecordEvent(profileName, projectName, eventID, action)
	return completed, started, nil
}

func (st *State) RenameTodo(profileName, projectName string, id int, newTitle string) (*Todo, error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return nil, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	newTitle = strings.TrimSpace(newTitle)
	if newTitle == "" {
		return nil, errors.New("title cannot be empty")
	}
	for i := range proj.Todos {
		if proj.Todos[i].ID == id {
			proj.Todos[i].Title = newTitle
			cp := proj.Todos[i]
			st.RecordEvent(profileName, projectName, id, "rename")
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("todo #%d not found in %s/%s", id, profileName, projectName)
}

func (st *State) RemoveTodos(profileName, projectName string, ids []int) (int, error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return 0, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	kept := make([]Todo, 0, len(proj.Todos))
	removed := 0
	for _, td := range proj.Todos {
		if idSet[td.ID] {
			removed++
			continue
		}
		kept = append(kept, td)
	}
	if removed == 0 {
		return 0, fmt.Errorf("no matching todos found in %s/%s", profileName, projectName)
	}
	proj.Todos = kept
	st.RecordEvent(profileName, projectName, 0, "rm")
	return removed, nil
}

func (st *State) ClearTodos(profileName, projectName string, doneOnly bool) (int, error) {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return 0, fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	if !doneOnly {
		count := len(proj.Todos)
		proj.Todos = []Todo{}
		proj.NextID = 1
		st.RecordEvent(profileName, projectName, 0, "clear")
		return count, nil
	}
	kept := make([]Todo, 0, len(proj.Todos))
	removed := 0
	for _, td := range proj.Todos {
		if td.Status == StatusDone {
			removed++
			continue
		}
		kept = append(kept, td)
	}
	proj.Todos = kept
	st.RecordEvent(profileName, projectName, 0, "clear")
	return removed, nil
}

func (st *State) RemoveProject(profileName, projectName string) error {
	prof := st.FindProfile(profileName)
	if prof == nil {
		return fmt.Errorf("profile %q not found", profileName)
	}
	idx := -1
	for i := range prof.Projects {
		if prof.Projects[i].Name == projectName {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("project %s/%s not found", profileName, projectName)
	}
	prof.Projects = append(prof.Projects[:idx], prof.Projects[idx+1:]...)

	target := profileName + "/" + projectName
	for dir, bound := range st.Bindings {
		if bound == target {
			delete(st.Bindings, dir)
		}
	}
	if st.ActiveProfile == profileName && st.ActiveProject == projectName {
		st.ActiveProfile = ""
		st.ActiveProject = ""
		st.pickFallbackActive()
	}
	st.bumpEvent(st.ActiveProfile, st.ActiveProject, 0, "rm-project")
	return nil
}

func (st *State) RemoveProfile(profileName string) error {
	idx := -1
	for i := range st.Profiles {
		if st.Profiles[i].Name == profileName {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("profile %q not found", profileName)
	}
	st.Profiles = append(st.Profiles[:idx], st.Profiles[idx+1:]...)
	prefix := profileName + "/"
	for dir, bound := range st.Bindings {
		if strings.HasPrefix(bound, prefix) {
			delete(st.Bindings, dir)
		}
	}
	if st.ActiveProfile == profileName {
		st.ActiveProfile = ""
		st.ActiveProject = ""
		st.pickFallbackActive()
	}
	st.bumpEvent(st.ActiveProfile, st.ActiveProject, 0, "rm-profile")
	return nil
}

func (st *State) pickFallbackActive() {
	for _, prof := range st.Profiles {
		if len(prof.Projects) > 0 {
			st.ActiveProfile = prof.Name
			st.ActiveProject = prof.Projects[0].Name
			return
		}
	}
}

func (st *State) bumpEvent(profileName, projectName string, todoID int, action string) {
	var seq int64 = 1
	if st.LastEvent != nil {
		seq = st.LastEvent.Seq + 1
	}
	st.LastEvent = &Event{
		Seq:     seq,
		Profile: profileName,
		Project: projectName,
		TodoID:  todoID,
		Action:  action,
		At:      nowMillis(),
	}
}

func (p *Project) Counts() (doing, blocked, todo, done int) {
	for _, td := range p.Todos {
		switch td.Status {
		case StatusDoing:
			doing++
		case StatusBlocked:
			blocked++
		case StatusDone:
			done++
		default:
			todo++
		}
	}
	return
}

// FormatOneLine returns a single-line smart summary for token-efficient write command output.
func (st *State) FormatOneLine(profileName, projectName string) string {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return fmt.Sprintf("[%s/%s] (not found)\n", profileName, projectName)
	}
	_, _, _, done := proj.Counts()
	total := len(proj.Todos)

	parts := []string{fmt.Sprintf("[%s/%s] %d/%d done", profileName, projectName, done, total)}

	var firstDoing, firstBlocked, firstTodo *Todo
	for i := range proj.Todos {
		td := &proj.Todos[i]
		switch td.Status {
		case StatusDoing:
			if firstDoing == nil {
				firstDoing = td
			}
		case StatusBlocked:
			if firstBlocked == nil {
				firstBlocked = td
			}
		case StatusTodo:
			if firstTodo == nil {
				firstTodo = td
			}
		}
	}

	if firstDoing != nil {
		parts = append(parts, fmt.Sprintf("doing #%d %s", firstDoing.ID, firstDoing.Title))
	}
	if firstBlocked != nil {
		seg := fmt.Sprintf("blocked #%d %s", firstBlocked.ID, firstBlocked.Title)
		if firstBlocked.Reason != "" {
			seg += " (" + firstBlocked.Reason + ")"
		}
		parts = append(parts, seg)
	}
	if firstTodo != nil {
		parts = append(parts, fmt.Sprintf("next #%d %s", firstTodo.ID, firstTodo.Title))
	}
	return strings.Join(parts, " · ") + "\n"
}

// FormatCompact returns a concise multi-line snapshot of a project (used by status/ls/-v).
func (st *State) FormatCompact(profileName, projectName string) string {
	_, proj := st.FindProject(profileName, projectName)
	if proj == nil {
		return fmt.Sprintf("[%s/%s] (not found)\n", profileName, projectName)
	}
	_, _, _, done := proj.Counts()
	total := len(proj.Todos)

	var b strings.Builder
	fmt.Fprintf(&b, "[%s/%s] %d/%d done\n", profileName, projectName, done, total)
	if total == 0 {
		b.WriteString("(empty)\n")
		return b.String()
	}

	var doingItems, blockedItems, todoItems, doneItems []Todo
	for _, td := range proj.Todos {
		switch td.Status {
		case StatusDoing:
			doingItems = append(doingItems, td)
		case StatusBlocked:
			blockedItems = append(blockedItems, td)
		case StatusDone:
			doneItems = append(doneItems, td)
		default:
			todoItems = append(todoItems, td)
		}
	}

	for _, td := range doingItems {
		fmt.Fprintf(&b, "● #%d %s\n", td.ID, td.Title)
	}
	for _, td := range blockedItems {
		if td.Reason != "" {
			fmt.Fprintf(&b, "▲ #%d %s (%s)\n", td.ID, td.Title, td.Reason)
		} else {
			fmt.Fprintf(&b, "▲ #%d %s\n", td.ID, td.Title)
		}
	}
	for _, td := range todoItems {
		fmt.Fprintf(&b, "○ #%d %s\n", td.ID, td.Title)
	}
	if len(doneItems) <= 5 {
		for _, td := range doneItems {
			fmt.Fprintf(&b, "✓ #%d %s\n", td.ID, td.Title)
		}
	} else {
		sort.Slice(doneItems, func(i, j int) bool { return doneItems[i].ID < doneItems[j].ID })
		for _, td := range doneItems[len(doneItems)-3:] {
			fmt.Fprintf(&b, "✓ #%d %s\n", td.ID, td.Title)
		}
		fmt.Fprintf(&b, "  (+%d earlier done)\n", len(doneItems)-3)
	}
	return b.String()
}

func nowMillis() int64 {
	return time.Now().UnixMilli()
}
