package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/fsnotify/fsnotify"

	"github.com/imeelinew/pace/internal/store"
)

const (
	narrowBreakpoint = 80
	sidebarWidth     = 28
	maxCompactDone   = 5
	shownCompactDone = 3
	mouseScrollLines = 2 // matches lazygit gui.scrollHeight default for smooth scrolling
	flashDuration    = 2200 * time.Millisecond
)

type stateReloadMsg struct {
	state *store.State
	err   error
}

type flashClearMsg struct {
	seq int64
}

type watchEventMsg struct{}

type followMode int

const (
	followGlobal followMode = iota // follows any agent update across all projects & tracks
	followLocal                    // locked to cwd's bound project (follows tracks inside it, ignores other repos)
	followPinned                   // user manually browsed to another project/track
)

type model struct {
	store        *store.Store
	watcher      *fsnotify.Watcher
	watchCh      chan struct{}
	cwd          string
	envTarget    string
	state        *store.State
	loadErr      error
	width        int
	height       int
	projectIdx   int
	trackIdx     int
	scroll       int
	mode         followMode
	preferGlobal bool
	showAllDone  bool
	lastSeq      int64
	flashSeq     int64
	flashTodoID  int
	flashAction  string
	flashActive  bool
}

var (
	colorPrimary   = lipgloss.AdaptiveColor{Light: "#111827", Dark: "#F3F4F6"}
	colorSecondary = lipgloss.AdaptiveColor{Light: "#4B5563", Dark: "#9CA3AF"}
	colorMuted     = lipgloss.AdaptiveColor{Light: "#9CA3AF", Dark: "#6B7280"}
	colorBorder    = lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#30363D"}
	colorAccent    = lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#38BDF8"}
	colorAccentBg  = lipgloss.AdaptiveColor{Light: "#E0F2FE", Dark: "#0C2D48"}
	colorDone      = lipgloss.AdaptiveColor{Light: "#059669", Dark: "#34D399"}
	colorFlash     = lipgloss.AdaptiveColor{Light: "#D97706", Dark: "#FBBF24"}

	styleBrand = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent).
			Background(colorAccentBg).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	styleFollowOn = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorDone)

	styleFollowOff = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleDivider = lipgloss.NewStyle().
			Foreground(colorBorder)

	styleSectionHeader = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorMuted)

	styleTrackTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	styleDoingBar = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent)

	styleDoingTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	styleBlockedBar = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorFlash)

	styleBlockedTitle = lipgloss.NewStyle().
				Foreground(colorPrimary)

	styleBlockedReason = lipgloss.NewStyle().
				Foreground(colorFlash)

	styleTodoBullet = lipgloss.NewStyle().
			Foreground(colorSecondary)

	styleTodoTitle = lipgloss.NewStyle().
			Foreground(colorPrimary)

	styleTodoID = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleDoneBullet = lipgloss.NewStyle().
			Foreground(colorDone)

	styleDoneTitle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Strikethrough(true)

	styleFlashTag = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorFlash)

	styleBarFilled = lipgloss.NewStyle().
			Foreground(colorAccent)

	styleBarDone = lipgloss.NewStyle().
			Foreground(colorDone)

	styleBarEmpty = lipgloss.NewStyle().
			Foreground(colorBorder)

	styleFooter = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleScrollThumb = lipgloss.NewStyle().
				Foreground(colorSecondary)

	styleScrollTrack = lipgloss.NewStyle().
				Foreground(colorBorder)

	styleSidebarProject = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorMuted)

	styleSidebarSelected = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorAccent)

	styleSidebarItem = lipgloss.NewStyle().
				Foreground(colorSecondary)
)

func envTarget() string {
	if v := strings.TrimSpace(os.Getenv("PACE_TRACK")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("PACE_PROJECT"))
}

func Run(st *store.Store) error {
	if err := st.EnsureDir(); err != nil {
		return err
	}
	initial, err := st.Load()
	if err != nil {
		initial = store.NewEmptyState()
	}

	watcher, wErr := fsnotify.NewWatcher()
	watchCh := make(chan struct{}, 1)
	if wErr == nil {
		_ = watcher.Add(st.Dir)
		go func() {
			for {
				select {
				case ev, ok := <-watcher.Events:
					if !ok {
						return
					}
					base := filepath.Base(ev.Name)
					if base == filepath.Base(st.StatePath) {
						select {
						case watchCh <- struct{}{}:
						default:
						}
					}
				case _, ok := <-watcher.Errors:
					if !ok {
						return
					}
				}
			}
		}()
	}

	cwd, _ := os.Getwd()
	m := model{
		store:     st,
		watcher:   watcher,
		watchCh:   watchCh,
		cwd:       cwd,
		envTarget: envTarget(),
		state:     initial,
		loadErr:   err,
		mode:      followGlobal,
	}
	if initial.LastEvent != nil {
		m.lastSeq = initial.LastEvent.Seq
	}
	m.initFollowTarget()

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, runErr := p.Run()
	if watcher != nil {
		_ = watcher.Close()
	}
	return runErr
}

func (m model) Init() tea.Cmd {
	return waitForWatch(m.watchCh)
}

func waitForWatch(ch <-chan struct{}) tea.Cmd {
	return func() tea.Msg {
		_, ok := <-ch
		if !ok {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
		return watchEventMsg{}
	}
}

func reloadStateCmd(st *store.Store) tea.Cmd {
	return func() tea.Msg {
		s, err := st.Load()
		return stateReloadMsg{state: s, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.clampScroll()
		return m, nil

	case watchEventMsg:
		return m, tea.Batch(reloadStateCmd(m.store), waitForWatch(m.watchCh))

	case stateReloadMsg:
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.loadErr = nil
		m.state = msg.state
		var cmds []tea.Cmd

		// If opened in a repo before --bind was run, auto-lock to the newly bound project.
		if m.mode == followGlobal && !m.preferGlobal {
			if bp, btr, ok := m.resolveLocalBinding(); ok {
				m.mode = followLocal
				m.selectLocal(bp, btr)
			}
		}

		if m.state.LastEvent != nil && m.state.LastEvent.Seq != m.lastSeq {
			ev := m.state.LastEvent
			m.lastSeq = ev.Seq

			switch m.mode {
			case followLocal:
				bp, btr, ok := m.resolveLocalBinding()
				if ok {
					matched := ev.Project == bp && (btr == "" || ev.Track == btr)
					if matched {
						prevProj, prevTrack := m.currentSelection()
						m.selectByName(ev.Project, ev.Track)
						if prevProj == nil || prevTrack == nil || prevProj.Name != ev.Project || prevTrack.Name != ev.Track {
							m.scroll = 0
						}
						m.triggerFlash(ev)
						seq := ev.Seq
						cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
							return flashClearMsg{seq: seq}
						}))
					} else {
						// Keep selection anchored on local binding.
						m.selectLocal(bp, btr)
					}
				} else {
					// Binding was removed; fall back to global follow.
					m.mode = followGlobal
					m.selectByName(ev.Project, ev.Track)
					m.scroll = 0
					m.triggerFlash(ev)
					seq := ev.Seq
					cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
						return flashClearMsg{seq: seq}
					}))
				}
			case followGlobal:
				m.selectByName(ev.Project, ev.Track)
				m.scroll = 0
				m.triggerFlash(ev)
				seq := ev.Seq
				cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
					return flashClearMsg{seq: seq}
				}))
			case followPinned:
				proj, tr := m.currentSelection()
				if proj != nil && tr != nil && ev.Project == proj.Name && ev.Track == tr.Name {
					m.triggerFlash(ev)
					seq := ev.Seq
					cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
						return flashClearMsg{seq: seq}
					}))
				}
			}
		} else {
			switch m.mode {
			case followLocal:
				if bp, btr, ok := m.resolveLocalBinding(); ok {
					m.selectLocal(bp, btr)
				}
			case followGlobal:
				m.syncSelectionToActive()
			}
		}
		m.clampSelection()
		m.clampScroll()
		return m, tea.Batch(cmds...)

	case flashClearMsg:
		if msg.seq == m.flashSeq {
			m.flashActive = false
		}
		return m, nil

	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scrollBy(-mouseScrollLines)
		case tea.MouseButtonWheelDown:
			m.scrollBy(mouseScrollLines)
		}
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "f":
			m.toggleFollowMode()
			return m, nil
		case "c":
			m.showAllDone = !m.showAllDone
			m.scroll = 0
			return m, nil
		case "j", "down":
			m.scrollBy(1)
			return m, nil
		case "k", "up":
			m.scrollBy(-1)
			return m, nil
		case "ctrl+d", "pgdown":
			_, listH, _ := m.viewportMetrics()
			m.scrollBy(maxInt(1, listH/2))
			return m, nil
		case "ctrl+u", "pgup":
			_, listH, _ := m.viewportMetrics()
			m.scrollBy(-maxInt(1, listH/2))
			return m, nil
		case "g", "home":
			m.scroll = 0
			return m, nil
		case "G", "end":
			m.scroll = m.maxScroll()
			return m, nil
		case "tab":
			if len(m.state.Projects) > 1 {
				m.mode = followPinned
				m.projectIdx = (m.projectIdx + 1) % len(m.state.Projects)
				m.trackIdx = 0
				m.scroll = 0
			}
			return m, nil
		case "shift+tab":
			if len(m.state.Projects) > 1 {
				m.mode = followPinned
				m.projectIdx = (m.projectIdx - 1 + len(m.state.Projects)) % len(m.state.Projects)
				m.trackIdx = 0
				m.scroll = 0
			}
			return m, nil
		case "l", "right", "]":
			m.stepTrack(1)
			return m, nil
		case "h", "left", "[":
			m.stepTrack(-1)
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			idx := int(msg.String()[0] - '1')
			if idx >= 0 && idx < len(m.state.Projects) {
				m.mode = followPinned
				m.projectIdx = idx
				m.trackIdx = 0
				m.scroll = 0
			}
			return m, nil
		}
	}
	return m, nil
}

func (m *model) stepTrack(delta int) {
	if len(m.state.Projects) == 0 {
		return
	}
	type pair struct{ p, t int }
	var all []pair
	cur := 0
	for i, proj := range m.state.Projects {
		for j := range proj.Tracks {
			if i == m.projectIdx && j == m.trackIdx {
				cur = len(all)
			}
			all = append(all, pair{i, j})
		}
	}
	if len(all) <= 1 {
		return
	}
	m.mode = followPinned
	next := (cur + delta + len(all)) % len(all)
	m.projectIdx = all[next].p
	m.trackIdx = all[next].t
	m.scroll = 0
}

func (m *model) resolveLocalBinding() (project, track string, ok bool) {
	if m.state == nil {
		return "", "", false
	}
	if m.envTarget != "" {
		if p, tr, isPair := store.ParseTargetPair(m.envTarget); isPair {
			if _, found := m.state.FindTrack(p, tr); found != nil {
				return p, tr, true
			}
		} else if !strings.Contains(m.envTarget, "/") {
			if proj := m.state.FindProject(m.envTarget); proj != nil {
				return proj.Name, "", true
			}
		}
	}
	if m.cwd != "" {
		if p, tr, found := m.state.LookupBinding(m.cwd); found {
			if tr != "" {
				if _, ftr := m.state.FindTrack(p, tr); ftr != nil {
					return p, tr, true
				}
			}
			if proj := m.state.FindProject(p); proj != nil {
				return proj.Name, "", true
			}
		}
	}
	return "", "", false
}

func (m *model) selectLocal(projectName, pinnedTrack string) {
	if pinnedTrack != "" {
		if m.selectByName(projectName, pinnedTrack) {
			return
		}
	}
	tr := m.state.DefaultTrackForProject(projectName)
	m.selectByName(projectName, tr)
}

func (m *model) initFollowTarget() {
	if bp, btr, ok := m.resolveLocalBinding(); ok {
		m.mode = followLocal
		m.selectLocal(bp, btr)
		m.clampSelection()
		return
	}
	m.mode = followGlobal
	m.syncSelectionToActive()
}

func (m *model) toggleFollowMode() {
	bp, btr, hasLocal := m.resolveLocalBinding()
	switch m.mode {
	case followLocal:
		m.mode = followGlobal
		m.preferGlobal = true
		m.syncSelectionToActive()
		m.scroll = 0
	case followGlobal:
		if hasLocal {
			m.mode = followLocal
			m.preferGlobal = false
			m.selectLocal(bp, btr)
			m.scroll = 0
		} else {
			m.mode = followPinned
		}
	case followPinned:
		if hasLocal {
			m.mode = followLocal
			m.preferGlobal = false
			m.selectLocal(bp, btr)
		} else {
			m.mode = followGlobal
			m.syncSelectionToActive()
		}
		m.scroll = 0
	}
}

func (m *model) triggerFlash(ev *store.Event) {
	m.flashSeq = ev.Seq
	m.flashTodoID = ev.TodoID
	m.flashAction = ev.Action
	m.flashActive = true
}

func (m *model) syncSelectionToActive() {
	if m.state == nil || len(m.state.Projects) == 0 {
		m.projectIdx = 0
		m.trackIdx = 0
		return
	}
	if m.state.ActiveProject != "" {
		if m.selectByName(m.state.ActiveProject, m.state.ActiveTrack) {
			return
		}
	}
	m.clampSelection()
}

func (m *model) selectByName(projectName, trackName string) bool {
	if m.state == nil {
		return false
	}
	for i, proj := range m.state.Projects {
		if proj.Name == projectName {
			m.projectIdx = i
			for j, tr := range proj.Tracks {
				if tr.Name == trackName {
					m.trackIdx = j
					return true
				}
			}
			m.trackIdx = 0
			return true
		}
	}
	return false
}

func (m *model) clampSelection() {
	if m.state == nil || len(m.state.Projects) == 0 {
		m.projectIdx = 0
		m.trackIdx = 0
		return
	}
	if m.projectIdx < 0 || m.projectIdx >= len(m.state.Projects) {
		m.projectIdx = 0
	}
	tracks := m.state.Projects[m.projectIdx].Tracks
	if len(tracks) == 0 {
		m.trackIdx = 0
	} else if m.trackIdx < 0 || m.trackIdx >= len(tracks) {
		m.trackIdx = 0
	}
}

func (m *model) currentSelection() (*store.Project, *store.Track) {
	if m.state == nil || len(m.state.Projects) == 0 {
		return nil, nil
	}
	m.clampSelection()
	proj := &m.state.Projects[m.projectIdx]
	if len(proj.Tracks) == 0 {
		return proj, nil
	}
	return proj, &proj.Tracks[m.trackIdx]
}

func (m model) View() string {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 60
	}
	if h <= 0 {
		h = 24
	}

	if m.state == nil || len(m.state.Projects) == 0 {
		return m.renderEmpty(w, h)
	}

	if w >= narrowBreakpoint {
		return m.renderWide(w, h)
	}
	return m.renderNarrow(w, h)
}

func (m model) renderEmpty(w, h int) string {
	badge := m.followBadge()
	header := joinLeftRight(styleBrand.Render("PACE"), badge, w-2)
	line := styleDivider.Render(strings.Repeat("─", maxInt(1, w-2)))

	body := lipgloss.JoinVertical(
		lipgloss.Center,
		styleTrackTitle.Render("Waiting for agent updates..."),
		"",
		styleFooter.Render("Agent quick start:"),
		styleTodoBullet.Render(`pace plan kit/v1 --start --bind "First step"`),
	)
	centered := lipgloss.Place(maxInt(1, w-2), maxInt(1, h-5), lipgloss.Center, lipgloss.Center, body)
	footer := styleFooter.Render("q quit")

	content := lipgloss.JoinVertical(lipgloss.Left, header, line, centered, footer)
	return lipgloss.NewStyle().Padding(0, 1).Render(content)
}

func (m model) followBadge() string {
	switch m.mode {
	case followLocal:
		return styleFollowOn.Render("● LOCAL")
	case followGlobal:
		return styleFollowOn.Render("● LIVE")
	default:
		return styleFollowOff.Render("○ PINNED")
	}
}

func (m model) renderNarrow(w, h int) string {
	innerW := maxInt(20, w-2)
	proj, tr := m.currentSelection()

	badge := m.followBadge()
	badgeW := lipgloss.Width(badge)
	tabsBudget := maxInt(8, innerW-badgeW-1)
	tabs := m.renderProjectTabs(tabsBudget)
	topBar := joinLeftRight(tabs, badge, innerW)
	sep := styleDivider.Render(strings.Repeat("─", innerW))

	var trackHeader string
	if tr != nil {
		trackHeader = m.renderTrackHeader(tr, innerW, false, "")
	} else if proj != nil {
		trackHeader = styleFooter.Render(fmt.Sprintf("%s / (no tracks)", proj.Name))
	}

	otherLine := m.renderOtherTracksLine(proj, tr, innerW)
	keyHints := truncateVisual("tab proj · h/l track · f follow · c done · q quit", innerW)
	footer := styleFooter.Render(keyHints)

	reserved := 5
	if otherLine != "" {
		reserved++
	}
	bodyHeight := maxInt(3, h-reserved)

	var body string
	if tr != nil {
		body = m.renderTodoList(proj.Name, tr, innerW, bodyHeight, true)
	} else {
		body = styleFooter.Render("(empty)")
	}

	parts := []string{topBar, sep, trackHeader, "", body}
	if otherLine != "" {
		parts = append(parts, otherLine)
	}
	parts = append(parts, footer)

	return lipgloss.NewStyle().Padding(0, 1).Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

func (m model) renderWide(w, h int) string {
	innerW := maxInt(60, w-2)
	proj, tr := m.currentSelection()

	title := styleBrand.Render("PACE")
	if proj != nil && tr != nil {
		title += styleFooter.Render(fmt.Sprintf("  %s / %s", proj.Name, tr.Name))
	}
	topBar := joinLeftRight(title, m.followBadge(), innerW)
	topSep := styleDivider.Render(strings.Repeat("─", innerW))

	footerText := "↑↓ scroll · h/l track · tab project · c toggle done · f follow · q quit"
	bottomSep := styleDivider.Render(strings.Repeat("─", innerW))
	footer := styleFooter.Render(truncateVisual(footerText, innerW))

	contentH := maxInt(5, h-4)
	leftW := sidebarWidth
	rightW := maxInt(30, innerW-leftW-3)

	sidebarLines := m.renderSidebar(leftW, contentH)
	sidebarBox := lipgloss.NewStyle().Width(leftW).Height(contentH).Render(sidebarLines)

	vBarLines := make([]string, contentH)
	for i := range vBarLines {
		vBarLines[i] = styleDivider.Render(" │ ")
	}
	vBar := strings.Join(vBarLines, "\n")

	var mainContent string
	if tr != nil {
		header := m.renderTrackHeader(tr, rightW, true, proj.Name)
		listH := maxInt(2, contentH-2)
		list := m.renderTodoList(proj.Name, tr, rightW, listH, false)
		mainContent = lipgloss.JoinVertical(lipgloss.Left, header, "", list)
	} else if proj != nil {
		mainContent = styleFooter.Render(fmt.Sprintf("Project %q has no tracks yet.", proj.Name))
	}
	mainBox := lipgloss.NewStyle().Width(rightW).Height(contentH).Render(mainContent)

	middle := lipgloss.JoinHorizontal(lipgloss.Top, sidebarBox, vBar, mainBox)

	return lipgloss.NewStyle().Padding(0, 1).Render(
		lipgloss.JoinVertical(lipgloss.Left, topBar, topSep, middle, bottomSep, footer),
	)
}

func (m model) renderProjectTabs(maxW int) string {
	var parts []string
	used := 0
	for i, proj := range m.state.Projects {
		var rendered string
		if i == m.projectIdx {
			rendered = styleTabActive.Render(proj.Name)
		} else {
			rendered = styleTabInactive.Render(proj.Name)
		}
		rw := lipgloss.Width(rendered)
		if used > 0 && used+rw+1 > maxW {
			break
		}
		parts = append(parts, rendered)
		used += rw + 1
	}
	return strings.Join(parts, " ")
}

func (m model) renderTrackHeader(tr *store.Track, width int, showProjectPrefix bool, projectName string) string {
	_, _, _, done := tr.Counts()
	total := len(tr.Todos)

	name := tr.Name
	if showProjectPrefix && projectName != "" {
		name = projectName + " / " + tr.Name
	}

	barWidth := 10
	if width >= 54 {
		barWidth = 14
	} else if width < 34 {
		barWidth = 6
	}
	bar := renderProgressBar(done, total, barWidth)
	countText := styleFooter.Render(fmt.Sprintf("%d/%d", done, total))
	right := bar + " " + countText
	rightW := lipgloss.Width(right)

	leftBudget := maxInt(6, width-rightW-2)
	left := styleTrackTitle.Render(truncateVisual(name, leftBudget))
	return joinLeftRight(left, right, width)
}

func (m model) renderSidebar(width, height int) string {
	var lines []string
	for i, proj := range m.state.Projects {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, styleSidebarProject.Render(truncateVisual(strings.ToUpper(proj.Name), width)))
		if len(proj.Tracks) == 0 {
			lines = append(lines, styleFooter.Render("  (empty)"))
			continue
		}
		for j, tr := range proj.Tracks {
			doing, blocked, _, done := tr.Counts()
			total := len(tr.Todos)
			selected := i == m.projectIdx && j == m.trackIdx

			prefix := "  "
			if selected {
				prefix = "▸ "
			}
			indicator := " "
			if doing > 0 {
				indicator = styleDoingBar.Render("●")
			} else if blocked > 0 {
				indicator = styleBlockedBar.Render("▲")
			} else if total > 0 && done == total {
				indicator = styleDoneBullet.Render("✓")
			}
			counter := styleFooter.Render(fmt.Sprintf("%d/%d", done, total))
			right := counter + " " + indicator
			rightW := lipgloss.Width(right)

			nameBudget := maxInt(4, width-rightW-3)
			name := truncateVisual(tr.Name, nameBudget)
			var left string
			if selected {
				left = styleSidebarSelected.Render(prefix + name)
			} else {
				left = styleSidebarItem.Render(prefix + name)
			}
			lines = append(lines, joinLeftRight(left, right, width))
		}
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m model) viewportMetrics() (listW, listH int, compact bool) {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 60
	}
	if h <= 0 {
		h = 24
	}
	if w >= narrowBreakpoint {
		innerW := maxInt(60, w-2)
		contentH := maxInt(5, h-4)
		rightW := maxInt(30, innerW-sidebarWidth-3)
		return rightW, maxInt(2, contentH-2), false
	}
	innerW := maxInt(20, w-2)
	proj, tr := m.currentSelection()
	reserved := 5
	if m.renderOtherTracksLine(proj, tr, innerW) != "" {
		reserved++
	}
	return innerW, maxInt(3, h-reserved), true
}

func (m model) maxScroll() int {
	proj, tr := m.currentSelection()
	if proj == nil || tr == nil || len(tr.Todos) == 0 {
		return 0
	}
	listW, listH, compact := m.viewportMetrics()
	lines := m.buildTodoLines(proj.Name, tr, listW, compact)
	if len(lines) > listH && listW > 12 {
		lines = m.buildTodoLines(proj.Name, tr, listW-2, compact)
	}
	return maxInt(0, len(lines)-listH)
}

func (m *model) clampScroll() {
	maxS := m.maxScroll()
	if m.scroll > maxS {
		m.scroll = maxS
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
}

func (m *model) scrollBy(delta int) {
	m.scroll += delta
	m.clampScroll()
}

func (m model) buildTodoLines(projectName string, tr *store.Track, width int, compact bool) []string {
	var doingItems, blockedItems, todoItems, doneItems []store.Todo
	for _, td := range tr.Todos {
		switch td.Status {
		case store.StatusDoing:
			doingItems = append(doingItems, td)
		case store.StatusBlocked:
			blockedItems = append(blockedItems, td)
		case store.StatusDone:
			doneItems = append(doneItems, td)
		default:
			todoItems = append(todoItems, td)
		}
	}

	isFlashed := func(id int) bool {
		if !m.flashActive || m.state.LastEvent == nil {
			return false
		}
		return m.state.LastEvent.Project == projectName &&
			m.state.LastEvent.Track == tr.Name &&
			m.flashTodoID == id
	}

	var lines []string

	if len(doingItems) > 0 {
		if !compact {
			lines = append(lines, styleSectionHeader.Render("NOW"))
		}
		for _, td := range doingItems {
			lines = append(lines, renderDoingItem(td, width, isFlashed(td.ID))...)
		}
		if len(blockedItems) > 0 || len(todoItems) > 0 || len(doneItems) > 0 {
			lines = append(lines, "")
		}
	}

	if len(blockedItems) > 0 {
		if !compact {
			lines = append(lines, styleSectionHeader.Render("BLOCKED"))
		}
		for _, td := range blockedItems {
			lines = append(lines, renderBlockedItem(td, width, isFlashed(td.ID))...)
		}
		if len(todoItems) > 0 || len(doneItems) > 0 {
			lines = append(lines, "")
		}
	}

	if len(todoItems) > 0 {
		if !compact {
			lines = append(lines, styleSectionHeader.Render("NEXT"))
		}
		for _, td := range todoItems {
			lines = append(lines, renderTodoItem(td, width, isFlashed(td.ID))...)
		}
		if len(doneItems) > 0 {
			lines = append(lines, "")
		}
	}

	if len(doneItems) > 0 {
		if compact {
			if len(doingItems) > 0 || len(blockedItems) > 0 || len(todoItems) > 0 {
				lines = append(lines, styleDivider.Render(strings.Repeat("─", maxInt(1, width))))
			}
		} else {
			lines = append(lines, styleSectionHeader.Render(fmt.Sprintf("DONE (%d)", len(doneItems))))
		}

		sort.Slice(doneItems, func(i, j int) bool { return doneItems[i].ID > doneItems[j].ID })

		visible := doneItems
		hidden := 0
		if !m.showAllDone && len(doneItems) > maxCompactDone {
			visible = doneItems[:shownCompactDone]
			hidden = len(doneItems) - shownCompactDone
		}

		for _, td := range visible {
			lines = append(lines, renderDoneItem(td, width, isFlashed(td.ID))...)
		}
		if hidden > 0 {
			lines = append(lines, styleFooter.Render(fmt.Sprintf("  +%d earlier done (press c)", hidden)))
		}
	}
	return lines
}

func (m model) renderTodoList(projectName string, tr *store.Track, width, height int, compact bool) string {
	if len(tr.Todos) == 0 {
		return styleFooter.Render("No todos in this track yet.")
	}

	lines := m.buildTodoLines(projectName, tr, width, compact)
	showScrollbar := len(lines) > height && width > 12
	contentW := width
	if showScrollbar {
		contentW = width - 2
		lines = m.buildTodoLines(projectName, tr, contentW, compact)
	}

	total := len(lines)
	maxS := maxInt(0, total-height)
	scroll := m.scroll
	if scroll > maxS {
		scroll = maxS
	}
	if scroll < 0 {
		scroll = 0
	}
	end := minInt(total, scroll+height)
	visibleLines := make([]string, 0, height)
	visibleLines = append(visibleLines, lines[scroll:end]...)

	for len(visibleLines) < height {
		visibleLines = append(visibleLines, "")
	}

	if !showScrollbar {
		return strings.Join(visibleLines, "\n")
	}

	thumbSize := maxInt(1, (height*height)/total)
	if thumbSize > height {
		thumbSize = height
	}
	thumbStart := 0
	if maxS > 0 && height > thumbSize {
		thumbStart = (scroll * (height - thumbSize)) / maxS
	}
	thumbEnd := thumbStart + thumbSize

	out := make([]string, height)
	for i := 0; i < height; i++ {
		line := visibleLines[i]
		lw := lipgloss.Width(line)
		pad := contentW - lw
		if pad < 0 {
			pad = 0
		}
		bar := styleScrollTrack.Render("│")
		if i >= thumbStart && i < thumbEnd {
			bar = styleScrollThumb.Render("┃")
		}
		out[i] = line + strings.Repeat(" ", pad+1) + bar
	}
	return strings.Join(out, "\n")
}

func renderDoingItem(td store.Todo, width int, flashed bool) []string {
	idStr := fmt.Sprintf("#%d", td.ID)
	tag := "NOW"
	if flashed {
		tag = "★ NOW"
	}
	tagRendered := styleFlashTag.Render(tag)
	if !flashed {
		tagRendered = styleDoingBar.Render(tag)
	}
	prefix := styleDoingBar.Render("▎● ") + styleTodoID.Render(idStr+" ")
	prefixW := lipgloss.Width(prefix)
	tagW := lipgloss.Width(tagRendered)

	firstBudget := maxInt(10, width-prefixW-tagW-2)
	wrapped := wrapWords(td.Title, firstBudget)
	out := make([]string, 0, len(wrapped))
	for i, part := range wrapped {
		if i == 0 {
			left := prefix + styleDoingTitle.Render(part)
			out = append(out, joinLeftRight(left, tagRendered, width))
		} else {
			indent := styleDoingBar.Render("▎") + strings.Repeat(" ", maxInt(1, prefixW-1))
			out = append(out, indent+styleDoingTitle.Render(part))
		}
	}
	return out
}

func renderBlockedItem(td store.Todo, width int, flashed bool) []string {
	idStr := fmt.Sprintf("#%d", td.ID)
	tag := "WAIT"
	if flashed {
		tag = "★ WAIT"
	}
	tagRendered := styleBlockedBar.Render(tag)
	prefix := styleBlockedBar.Render("▎▲ ") + styleTodoID.Render(idStr+" ")
	prefixW := lipgloss.Width(prefix)
	tagW := lipgloss.Width(tagRendered)

	firstBudget := maxInt(10, width-prefixW-tagW-2)
	wrapped := wrapWords(td.Title, firstBudget)
	out := make([]string, 0, len(wrapped)+1)
	for i, part := range wrapped {
		if i == 0 {
			left := prefix + styleBlockedTitle.Render(part)
			out = append(out, joinLeftRight(left, tagRendered, width))
		} else {
			indent := styleBlockedBar.Render("▎") + strings.Repeat(" ", maxInt(1, prefixW-1))
			out = append(out, indent+styleBlockedTitle.Render(part))
		}
	}
	if td.Reason != "" {
		reasonPrefix := styleBlockedBar.Render("▎  ↳ ")
		rBudget := maxInt(10, width-lipgloss.Width(reasonPrefix)-1)
		for i, part := range wrapWords(td.Reason, rBudget) {
			if i == 0 {
				out = append(out, reasonPrefix+styleBlockedReason.Render(part))
			} else {
				out = append(out, styleBlockedBar.Render("▎    ")+styleBlockedReason.Render(part))
			}
		}
	}
	return out
}

func renderTodoItem(td store.Todo, width int, flashed bool) []string {
	idStr := fmt.Sprintf("#%d", td.ID)
	prefix := " " + styleTodoBullet.Render("○ ") + styleTodoID.Render(idStr+" ")
	prefixW := lipgloss.Width(prefix)

	tagRendered := ""
	tagW := 0
	if flashed {
		tagRendered = styleFlashTag.Render("NEW")
		tagW = lipgloss.Width(tagRendered) + 1
	}

	budget := maxInt(10, width-prefixW-tagW)
	wrapped := wrapWords(td.Title, budget)
	out := make([]string, 0, len(wrapped))
	for i, part := range wrapped {
		if i == 0 {
			left := prefix + styleTodoTitle.Render(part)
			if flashed {
				out = append(out, joinLeftRight(left, tagRendered, width))
			} else {
				out = append(out, left)
			}
		} else {
			out = append(out, strings.Repeat(" ", prefixW)+styleTodoTitle.Render(part))
		}
	}
	return out
}

func renderDoneItem(td store.Todo, width int, flashed bool) []string {
	idStr := fmt.Sprintf("#%d", td.ID)
	prefix := " " + styleDoneBullet.Render("✓ ") + styleTodoID.Render(idStr+" ")
	prefixW := lipgloss.Width(prefix)

	tagRendered := ""
	tagW := 0
	if flashed {
		tagRendered = styleDoneBullet.Render("DONE")
		tagW = lipgloss.Width(tagRendered) + 1
	}

	budget := maxInt(8, width-prefixW-tagW)
	title := truncateVisual(td.Title, budget)
	left := prefix + styleDoneTitle.Render(title)
	if flashed {
		return []string{joinLeftRight(left, tagRendered, width)}
	}
	return []string{left}
}

func (m model) renderOtherTracksLine(proj *store.Project, active *store.Track, width int) string {
	if proj == nil || len(proj.Tracks) <= 1 {
		return ""
	}
	var items []string
	for _, tr := range proj.Tracks {
		if active != nil && tr.Name == active.Name {
			continue
		}
		_, _, _, done := tr.Counts()
		items = append(items, fmt.Sprintf("%s %d/%d", tr.Name, done, len(tr.Todos)))
	}
	if len(items) == 0 {
		return ""
	}
	line := "other: " + strings.Join(items, " · ")
	return styleFooter.Render(truncateVisual(line, width))
}

func renderProgressBar(done, total, width int) string {
	if width <= 0 {
		return ""
	}
	filled := 0
	if total > 0 {
		filled = (done * width) / total
		if done > 0 && filled == 0 {
			filled = 1
		}
		if filled > width {
			filled = width
		}
	}
	empty := width - filled
	fillStyle := styleBarFilled
	if total > 0 && done == total {
		fillStyle = styleBarDone
	}
	return fillStyle.Render(strings.Repeat("━", filled)) + styleBarEmpty.Render(strings.Repeat("─", empty))
}

func joinLeftRight(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	gap := width - lw - rw
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func truncateVisual(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	runes := []rune(s)
	var b strings.Builder
	cur := 0
	for _, r := range runes {
		rw := lipgloss.Width(string(r))
		if cur+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	b.WriteRune('…')
	return b.String()
}

func wrapWords(s string, maxW int) []string {
	if maxW <= 4 {
		return []string{truncateVisual(s, maxW)}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	curW := 0

	flushLongToken := func(token string) {
		var b strings.Builder
		w := 0
		for _, r := range token {
			rw := lipgloss.Width(string(r))
			if w > 0 && w+rw > maxW {
				lines = append(lines, b.String())
				b.Reset()
				w = 0
			}
			b.WriteRune(r)
			w += rw
		}
		if b.Len() > 0 {
			cur = b.String()
			curW = w
		}
	}

	for _, word := range words {
		ww := lipgloss.Width(word)
		if cur == "" {
			if ww <= maxW {
				cur = word
				curW = ww
			} else {
				flushLongToken(word)
			}
			continue
		}
		if curW+1+ww <= maxW {
			cur += " " + word
			curW += 1 + ww
		} else {
			lines = append(lines, cur)
			cur = ""
			curW = 0
			if ww <= maxW {
				cur = word
				curW = ww
			} else {
				flushLongToken(word)
			}
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
