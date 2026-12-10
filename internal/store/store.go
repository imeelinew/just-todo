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

const CurrentVersion = 2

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

type Track struct {
	Name      string `json:"name"`
	NextID    int    `json:"next_id"`
	UpdatedAt int64  `json:"updated_at"`
	Todos     []Todo `json:"todos"`
}

type Project struct {
	Name        string  `json:"name"`
	ActiveTrack string  `json:"active_track,omitempty"`
	Tracks      []Track `json:"tracks"`
}

type Event struct {
	Seq     int64  `json:"seq"`
	Project string `json:"project"`
	Track   string `json:"track"`
	TodoID  int    `json:"todo_id,omitempty"`
	Action  string `json:"action"`
	At      int64  `json:"at"`
}

type State struct {
	Version       int               `json:"version"`
	ActiveProject string            `json:"active_project,omitempty"`
	ActiveTrack   string            `json:"active_track,omitempty"`
	Bindings      map[string]string `json:"bindings,omitempty"` // absDir -> "project" or "project/track"
	Projects      []Project         `json:"projects"`
	LastEvent     *Event            `json:"last_event,omitempty"`
}

// v1 legacy types for transparent auto-migration from Profile -> Project -> Todos.
type v1Event struct {
	Seq     int64  `json:"seq"`
	Profile string `json:"profile"`
	Project string `json:"project"`
	TodoID  int    `json:"todo_id,omitempty"`
	Action  string `json:"action"`
	At      int64  `json:"at"`
}

type v1Profile struct {
	Name     string  `json:"name"`
	Projects []Track `json:"projects"`
}

type v1State struct {
	Version       int               `json:"version"`
	ActiveProfile string            `json:"active_profile,omitempty"`
	ActiveProject string            `json:"active_project,omitempty"`
	Bindings      map[string]string `json:"bindings,omitempty"`
	Profiles      []v1Profile       `json:"profiles"`
	LastEvent     *v1Event          `json:"last_event,omitempty"`
}

type Store struct {
	Dir       string
	StatePath string
	LockPath  string
}

func DefaultDir() (string, error) {
	if env := strings.TrimSpace(os.Getenv("PACE_HOME")); env != "" {
		return filepath.Clean(env), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".pace"), nil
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
		Projects: []Project{},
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

func migrateV1(raw []byte) (*State, error) {
	var old v1State
	if err := json.Unmarshal(raw, &old); err != nil {
		return nil, err
	}
	st := &State{
		Version:       CurrentVersion,
		ActiveProject: old.ActiveProfile,
		ActiveTrack:   old.ActiveProject,
		Bindings:      old.Bindings,
		Projects:      make([]Project, 0, len(old.Profiles)),
	}
	for _, prof := range old.Profiles {
		proj := Project{
			Name:   prof.Name,
			Tracks: prof.Projects,
		}
		// Pick the most recently updated track as the project's ActiveTrack.
		var latestAt int64 = -1
		for _, tr := range proj.Tracks {
			if tr.UpdatedAt >= latestAt {
				latestAt = tr.UpdatedAt
				proj.ActiveTrack = tr.Name
			}
		}
		if prof.Name == old.ActiveProfile && old.ActiveProject != "" {
			proj.ActiveTrack = old.ActiveProject
		}
		st.Projects = append(st.Projects, proj)
	}
	if old.LastEvent != nil {
		st.LastEvent = &Event{
			Seq:     old.LastEvent.Seq,
			Project: old.LastEvent.Profile,
			Track:   old.LastEvent.Project,
			TodoID:  old.LastEvent.TodoID,
			Action:  old.LastEvent.Action,
			At:      old.LastEvent.At,
		}
	}
	return st, nil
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

	var probe struct {
		Version  int             `json:"version"`
		Profiles json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("parse state json: %w", err)
	}

	var st *State
	if probe.Version < 2 && len(probe.Profiles) > 0 {
		st, err = migrateV1(data)
		if err != nil {
			return nil, fmt.Errorf("migrate v1 state: %w", err)
		}
	} else {
		var parsed State
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("parse state json: %w", err)
		}
		st = &parsed
	}

	st.Version = CurrentVersion
	if st.Bindings == nil {
		st.Bindings = map[string]string{}
	}
	if st.Projects == nil {
		st.Projects = []Project{}
	}
	for i := range st.Projects {
		if st.Projects[i].Tracks == nil {
			st.Projects[i].Tracks = []Track{}
		}
		for j := range st.Projects[i].Tracks {
			if st.Projects[i].Tracks[j].Todos == nil {
				st.Projects[i].Tracks[j].Todos = []Todo{}
			}
			if st.Projects[i].Tracks[j].NextID <= 0 {
				maxID := 0
				for _, td := range st.Projects[i].Tracks[j].Todos {
					if td.ID > maxID {
						maxID = td.ID
					}
				}
				st.Projects[i].Tracks[j].NextID = maxID + 1
			}
		}
		if st.Projects[i].ActiveTrack == "" && len(st.Projects[i].Tracks) > 0 {
			st.Projects[i].ActiveTrack = st.Projects[i].Tracks[len(st.Projects[i].Tracks)-1].Name
		}
	}
	return st, nil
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

func ParseTargetPair(raw string) (project, track string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	parts := strings.SplitN(raw, "/", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	p := strings.TrimSpace(parts[0])
	tr := strings.TrimSpace(parts[1])
	if p == "" || tr == "" || strings.Contains(tr, "/") {
		return "", "", false
	}
	return p, tr, true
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

// LookupBinding returns the bound project (and optional pinned track, if legacy "project/track" format)
// for the longest matching ancestor directory of cwd.
func (st *State) LookupBinding(cwd string) (project, track string, ok bool) {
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
				bestTarget = strings.TrimSpace(target)
			}
		}
	}
	if bestTarget == "" {
		return "", "", false
	}
	if p, tr, isPair := ParseTargetPair(bestTarget); isPair {
		return p, tr, true
	}
	if !strings.Contains(bestTarget, "/") {
		return bestTarget, "", true
	}
	return "", "", false
}

// DefaultTrackForProject returns the project's active track (or latest track if unset).
func (st *State) DefaultTrackForProject(projectName string) string {
	proj := st.FindProject(projectName)
	if proj == nil || len(proj.Tracks) == 0 {
		return ""
	}
	if proj.ActiveTrack != "" {
		for _, tr := range proj.Tracks {
			if tr.Name == proj.ActiveTrack {
				return proj.ActiveTrack
			}
		}
	}
	best := proj.Tracks[0]
	for _, tr := range proj.Tracks[1:] {
		if tr.UpdatedAt >= best.UpdatedAt {
			best = tr
		}
	}
	return best.Name
}

func (st *State) ResolveTarget(explicit, envTarget, cwd string) (project, track string, err error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		if p, tr, ok := ParseTargetPair(explicit); ok {
			return p, tr, nil
		}
		if strings.Contains(explicit, "/") {
			return "", "", fmt.Errorf("invalid target %q: expected project/track", explicit)
		}
		// Single name: treat as track under bound or active project, or unique existing track.
		if bp, _, ok := st.LookupBinding(cwd); ok {
			return bp, explicit, nil
		}
		if st.ActiveProject != "" {
			return st.ActiveProject, explicit, nil
		}
		var matches []string
		for _, proj := range st.Projects {
			for _, tr := range proj.Tracks {
				if tr.Name == explicit {
					matches = append(matches, proj.Name)
				}
			}
		}
		if len(matches) == 1 {
			return matches[0], explicit, nil
		}
		return "default", explicit, nil
	}

	if envTarget = strings.TrimSpace(envTarget); envTarget != "" {
		if p, tr, ok := ParseTargetPair(envTarget); ok {
			return p, tr, nil
		}
		if !strings.Contains(envTarget, "/") {
			if tr := st.DefaultTrackForProject(envTarget); tr != "" {
				return envTarget, tr, nil
			}
		}
		return "", "", fmt.Errorf("invalid PACE_TRACK %q: expected project/track", envTarget)
	}

	if bp, btr, ok := st.LookupBinding(cwd); ok {
		if btr != "" {
			return bp, btr, nil
		}
		if tr := st.DefaultTrackForProject(bp); tr != "" {
			return bp, tr, nil
		}
	}

	if st.ActiveProject != "" && st.ActiveTrack != "" {
		return st.ActiveProject, st.ActiveTrack, nil
	}

	return "", "", errors.New("no active track; specify <project>/<track> (e.g. pace plan kit/v1 \"First step\") or run pace use <project>/<track>")
}

func (st *State) FindProject(name string) *Project {
	for i := range st.Projects {
		if st.Projects[i].Name == name {
			return &st.Projects[i]
		}
	}
	return nil
}

func (st *State) FindTrack(projectName, trackName string) (*Project, *Track) {
	proj := st.FindProject(projectName)
	if proj == nil {
		return nil, nil
	}
	for i := range proj.Tracks {
		if proj.Tracks[i].Name == trackName {
			return proj, &proj.Tracks[i]
		}
	}
	return proj, nil
}

func (st *State) EnsureTrack(projectName, trackName string) (*Project, *Track, error) {
	pName, err := NormalizeName(projectName)
	if err != nil {
		return nil, nil, fmt.Errorf("project: %w", err)
	}
	tName, err := NormalizeName(trackName)
	if err != nil {
		return nil, nil, fmt.Errorf("track: %w", err)
	}

	projIdx := -1
	for i := range st.Projects {
		if st.Projects[i].Name == pName {
			projIdx = i
			break
		}
	}
	if projIdx == -1 {
		st.Projects = append(st.Projects, Project{
			Name:   pName,
			Tracks: []Track{},
		})
		projIdx = len(st.Projects) - 1
	}

	proj := &st.Projects[projIdx]
	trIdx := -1
	for i := range proj.Tracks {
		if proj.Tracks[i].Name == tName {
			trIdx = i
			break
		}
	}
	if trIdx == -1 {
		proj.Tracks = append(proj.Tracks, Track{
			Name:      tName,
			NextID:    1,
			UpdatedAt: nowMillis(),
			Todos:     []Todo{},
		})
		trIdx = len(proj.Tracks) - 1
	}
	tr := &proj.Tracks[trIdx]
	if tr.NextID <= 0 {
		tr.NextID = 1
	}
	return proj, tr, nil
}

func (st *State) RecordEvent(projectName, trackName string, todoID int, action string) {
	var seq int64 = 1
	if st.LastEvent != nil {
		seq = st.LastEvent.Seq + 1
	}
	now := nowMillis()
	st.ActiveProject = projectName
	st.ActiveTrack = trackName
	if proj, tr := st.FindTrack(projectName, trackName); proj != nil && tr != nil {
		proj.ActiveTrack = trackName
		tr.UpdatedAt = now
	}
	st.LastEvent = &Event{
		Seq:     seq,
		Project: projectName,
		Track:   trackName,
		TodoID:  todoID,
		Action:  action,
		At:      now,
	}
}

// BindDir binds dir (or its enclosing git root, if inside a git repo) to projectName.
// Binding at the project level lets the repo's TUI follow new tracks created in the same project
// while staying isolated from other repositories.
func (st *State) BindDir(dir, projectName, trackName string) (string, error) {
	if trackName != "" {
		if _, _, err := st.EnsureTrack(projectName, trackName); err != nil {
			return "", err
		}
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
	st.Bindings[bound] = projectName
	if trackName != "" {
		st.RecordEvent(projectName, trackName, 0, "use")
	}
	return bound, nil
}

func (st *State) AddTodos(projectName, trackName string, rawTitles []string, startFirst, replace bool) ([]Todo, error) {
	_, tr, err := st.EnsureTrack(projectName, trackName)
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
		tr.Todos = []Todo{}
		tr.NextID = 1
	}

	hasDoing := batchHasDoing
	if !hasDoing {
		for _, td := range tr.Todos {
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
			ID:     tr.NextID,
			Title:  item.title,
			Status: status,
		}
		tr.NextID++
		tr.Todos = append(tr.Todos, td)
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
	st.RecordEvent(projectName, trackName, focusID, action)
	return added, nil
}

func (st *State) SetStatus(projectName, trackName string, ids []int, status Status, advanceNext bool) ([]Todo, *Todo, error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return nil, nil, fmt.Errorf("track %s/%s not found", projectName, trackName)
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
	for i := range tr.Todos {
		if idSet[tr.Todos[i].ID] {
			tr.Todos[i].Status = status
			if status != StatusBlocked {
				tr.Todos[i].Reason = ""
			}
			changed = append(changed, tr.Todos[i])
			found[tr.Todos[i].ID] = true
		}
	}
	for _, id := range ids {
		if !found[id] {
			return nil, nil, fmt.Errorf("todo #%d not found in %s/%s", id, projectName, trackName)
		}
	}

	var promoted *Todo
	if status == StatusDone && advanceNext {
		hasDoing := false
		for _, td := range tr.Todos {
			if td.Status == StatusDoing {
				hasDoing = true
				break
			}
		}
		if !hasDoing {
			for i := range tr.Todos {
				if tr.Todos[i].Status == StatusTodo {
					tr.Todos[i].Status = StatusDoing
					tr.Todos[i].Reason = ""
					cp := tr.Todos[i]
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
	st.RecordEvent(projectName, trackName, eventID, string(status))
	return changed, promoted, nil
}

func (st *State) BlockTodos(projectName, trackName string, ids []int, reason string) ([]Todo, error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return nil, fmt.Errorf("track %s/%s not found", projectName, trackName)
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
	for i := range tr.Todos {
		if idSet[tr.Todos[i].ID] {
			tr.Todos[i].Status = StatusBlocked
			tr.Todos[i].Reason = reason
			changed = append(changed, tr.Todos[i])
			found[tr.Todos[i].ID] = true
		}
	}
	for _, id := range ids {
		if !found[id] {
			return nil, fmt.Errorf("todo #%d not found in %s/%s", id, projectName, trackName)
		}
	}

	st.RecordEvent(projectName, trackName, changed[len(changed)-1].ID, string(StatusBlocked))
	return changed, nil
}

// AdvanceNext completes current doing item(s) (if any) and starts the next todo item.
func (st *State) AdvanceNext(projectName, trackName string) (completed []Todo, started *Todo, err error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return nil, nil, fmt.Errorf("track %s/%s not found", projectName, trackName)
	}

	for i := range tr.Todos {
		if tr.Todos[i].Status == StatusDoing {
			tr.Todos[i].Status = StatusDone
			tr.Todos[i].Reason = ""
			completed = append(completed, tr.Todos[i])
		}
	}

	for i := range tr.Todos {
		if tr.Todos[i].Status == StatusTodo {
			tr.Todos[i].Status = StatusDoing
			tr.Todos[i].Reason = ""
			cp := tr.Todos[i]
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
	st.RecordEvent(projectName, trackName, eventID, action)
	return completed, started, nil
}

func (st *State) RenameTodo(projectName, trackName string, id int, newTitle string) (*Todo, error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return nil, fmt.Errorf("track %s/%s not found", projectName, trackName)
	}
	newTitle = strings.TrimSpace(newTitle)
	if newTitle == "" {
		return nil, errors.New("title cannot be empty")
	}
	for i := range tr.Todos {
		if tr.Todos[i].ID == id {
			tr.Todos[i].Title = newTitle
			cp := tr.Todos[i]
			st.RecordEvent(projectName, trackName, id, "rename")
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("todo #%d not found in %s/%s", id, projectName, trackName)
}

func (st *State) RemoveTodos(projectName, trackName string, ids []int) (int, error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return 0, fmt.Errorf("track %s/%s not found", projectName, trackName)
	}
	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	kept := make([]Todo, 0, len(tr.Todos))
	removed := 0
	for _, td := range tr.Todos {
		if idSet[td.ID] {
			removed++
			continue
		}
		kept = append(kept, td)
	}
	if removed == 0 {
		return 0, fmt.Errorf("no matching todos found in %s/%s", projectName, trackName)
	}
	tr.Todos = kept
	st.RecordEvent(projectName, trackName, 0, "rm")
	return removed, nil
}

func (st *State) ClearTodos(projectName, trackName string, doneOnly bool) (int, error) {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return 0, fmt.Errorf("track %s/%s not found", projectName, trackName)
	}
	if !doneOnly {
		count := len(tr.Todos)
		tr.Todos = []Todo{}
		tr.NextID = 1
		st.RecordEvent(projectName, trackName, 0, "clear")
		return count, nil
	}
	kept := make([]Todo, 0, len(tr.Todos))
	removed := 0
	for _, td := range tr.Todos {
		if td.Status == StatusDone {
			removed++
			continue
		}
		kept = append(kept, td)
	}
	tr.Todos = kept
	st.RecordEvent(projectName, trackName, 0, "clear")
	return removed, nil
}

func (st *State) RemoveTrack(projectName, trackName string) error {
	proj := st.FindProject(projectName)
	if proj == nil {
		return fmt.Errorf("project %q not found", projectName)
	}
	idx := -1
	for i := range proj.Tracks {
		if proj.Tracks[i].Name == trackName {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("track %s/%s not found", projectName, trackName)
	}
	proj.Tracks = append(proj.Tracks[:idx], proj.Tracks[idx+1:]...)

	if proj.ActiveTrack == trackName {
		proj.ActiveTrack = ""
		if len(proj.Tracks) > 0 {
			proj.ActiveTrack = proj.Tracks[len(proj.Tracks)-1].Name
		}
	}

	target := projectName + "/" + trackName
	for dir, bound := range st.Bindings {
		if bound == target {
			delete(st.Bindings, dir)
		}
	}
	if st.ActiveProject == projectName && st.ActiveTrack == trackName {
		st.ActiveProject = ""
		st.ActiveTrack = ""
		st.pickFallbackActive()
	}
	st.bumpEvent(st.ActiveProject, st.ActiveTrack, 0, "rm-track")
	return nil
}

func (st *State) RemoveProject(projectName string) error {
	idx := -1
	for i := range st.Projects {
		if st.Projects[i].Name == projectName {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("project %q not found", projectName)
	}
	st.Projects = append(st.Projects[:idx], st.Projects[idx+1:]...)
	prefix := projectName + "/"
	for dir, bound := range st.Bindings {
		if bound == projectName || strings.HasPrefix(bound, prefix) {
			delete(st.Bindings, dir)
		}
	}
	if st.ActiveProject == projectName {
		st.ActiveProject = ""
		st.ActiveTrack = ""
		st.pickFallbackActive()
	}
	st.bumpEvent(st.ActiveProject, st.ActiveTrack, 0, "rm-project")
	return nil
}

func (st *State) pickFallbackActive() {
	for _, proj := range st.Projects {
		if len(proj.Tracks) > 0 {
			st.ActiveProject = proj.Name
			st.ActiveTrack = st.DefaultTrackForProject(proj.Name)
			return
		}
	}
}

func (st *State) bumpEvent(projectName, trackName string, todoID int, action string) {
	var seq int64 = 1
	if st.LastEvent != nil {
		seq = st.LastEvent.Seq + 1
	}
	st.LastEvent = &Event{
		Seq:     seq,
		Project: projectName,
		Track:   trackName,
		TodoID:  todoID,
		Action:  action,
		At:      nowMillis(),
	}
}

func (t *Track) Counts() (doing, blocked, todo, done int) {
	for _, td := range t.Todos {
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
func (st *State) FormatOneLine(projectName, trackName string) string {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return fmt.Sprintf("[%s/%s] (not found)\n", projectName, trackName)
	}
	_, _, _, done := tr.Counts()
	total := len(tr.Todos)

	parts := []string{fmt.Sprintf("[%s/%s] %d/%d done", projectName, trackName, done, total)}

	var firstDoing, firstBlocked, firstTodo *Todo
	for i := range tr.Todos {
		td := &tr.Todos[i]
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

// FormatCompact returns a concise multi-line snapshot of a track (used by status/ls/-v).
func (st *State) FormatCompact(projectName, trackName string) string {
	_, tr := st.FindTrack(projectName, trackName)
	if tr == nil {
		return fmt.Sprintf("[%s/%s] (not found)\n", projectName, trackName)
	}
	_, _, _, done := tr.Counts()
	total := len(tr.Todos)

	var b strings.Builder
	fmt.Fprintf(&b, "[%s/%s] %d/%d done\n", projectName, trackName, done, total)
	if total == 0 {
		b.WriteString("(empty)\n")
		return b.String()
	}

	var doingItems, blockedItems, todoItems, doneItems []Todo
	for _, td := range tr.Todos {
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
