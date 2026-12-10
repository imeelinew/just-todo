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
	sidebarWidth     = 26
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
	followGlobal followMode = iota // follows any agent update across all projects
	followLocal                    // locked to cwd's bound project (ignores other repos' updates)
	followPinned                   // user manually browsed to another profile/project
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
	profileIdx   int
	projectIdx   int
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

	styleProjectTitle = lipgloss.NewStyle().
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

	styleSidebarProfile = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorMuted)

	styleSidebarSelected = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorAccent)

	styleSidebarItem = lipgloss.NewStyle().
				Foreground(colorSecondary)
)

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
		envTarget: strings.TrimSpace(os.Getenv("PACE_PROJECT")),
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
		// Small coalesce window to let rapid atomic renames settle.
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
			if bp, bpr, ok := m.resolveLocalBinding(); ok {
				m.mode = followLocal
				m.selectByName(bp, bpr)
			}
		}

		if m.state.LastEvent != nil && m.state.LastEvent.Seq != m.lastSeq {
			ev := m.state.LastEvent
			m.lastSeq = ev.Seq

			switch m.mode {
			case followLocal:
				bp, bpr, ok := m.resolveLocalBinding()
				if ok {
					m.selectByName(bp, bpr)
					if ev.Profile == bp && ev.Project == bpr {
						m.triggerFlash(ev)
						seq := ev.Seq
						cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
							return flashClearMsg{seq: seq}
						}))
					}
				} else {
					// Binding was removed; fall back to global follow.
					m.mode = followGlobal
					m.selectByName(ev.Profile, ev.Project)
					m.scroll = 0
					m.triggerFlash(ev)
					seq := ev.Seq
					cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
						return flashClearMsg{seq: seq}
					}))
				}
			case followGlobal:
				m.selectByName(ev.Profile, ev.Project)
				m.scroll = 0
				m.triggerFlash(ev)
				seq := ev.Seq
				cmds = append(cmds, tea.Tick(flashDuration, func(time.Time) tea.Msg {
					return flashClearMsg{seq: seq}
				}))
			case followPinned:
				prof, proj := m.currentSelection()
				if prof != nil && proj != nil && ev.Profile == prof.Name && ev.Project == proj.Name {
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
				if bp, bpr, ok := m.resolveLocalBinding(); ok {
					m.selectByName(bp, bpr)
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
			if len(m.state.Profiles) > 1 {
				m.mode = followPinned
				m.profileIdx = (m.profileIdx + 1) % len(m.state.Profiles)
				m.projectIdx = 0
				m.scroll = 0
			}
			return m, nil
		case "shift+tab":
			if len(m.state.Profiles) > 1 {
				m.mode = followPinned
				m.profileIdx = (m.profileIdx - 1 + len(m.state.Profiles)) % len(m.state.Profiles)
				m.projectIdx = 0
				m.scroll = 0
			}
			return m, nil
		case "l", "right", "]":
			m.stepProject(1)
			return m, nil
		case "h", "left", "[":
			m.stepProject(-1)
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			idx := int(msg.String()[0] - '1')
			if idx >= 0 && idx < len(m.state.Profiles) {
				m.mode = followPinned
				m.profileIdx = idx
				m.projectIdx = 0
				m.scroll = 0
			}
			return m, nil
		}
	}
	return m, nil
}

func (m *model) stepProject(delta int) {
	if len(m.state.Profiles) == 0 {
		return
	}
	// Flatten (profileIdx, projectIdx) pairs so h/l smoothly navigates across projects.
	type pair struct{ p, pr int }
	var all []pair
	cur := 0
	for i, prof := range m.state.Profiles {
		for j := range prof.Projects {
			if i == m.profileIdx && j == m.projectIdx {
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
	m.profileIdx = all[next].p
	m.projectIdx = all[next].pr
	m.scroll = 0
}

func (m *model) resolveLocalBinding() (string, string, bool) {
	if m.state == nil {
		return "", "", false
	}
	if m.envTarget != "" {
		if p, pr, ok := store.ParseTargetPair(m.envTarget); ok {
			if _, proj := m.state.FindProject(p, pr); proj != nil {
				return p, pr, true
			}
		}
	}
	if m.cwd != "" {
		if p, pr, ok := m.state.LookupBinding(m.cwd); ok {
			if _, proj := m.state.FindProject(p, pr); proj != nil {
				return p, pr, true
			}
		}
	}
	return "", "", false
}

func (m *model) initFollowTarget() {
	if bp, bpr, ok := m.resolveLocalBinding(); ok {
		m.mode = followLocal
		m.selectByName(bp, bpr)
		m.clampSelection()
		return
	}
	m.mode = followGlobal
	m.syncSelectionToActive()
}

func (m *model) toggleFollowMode() {
	bp, bpr, hasLocal := m.resolveLocalBinding()
	switch m.mode {
	case followLocal:
		// Switch from repo-locked to global follow.
		m.mode = followGlobal
		m.preferGlobal = true
		m.syncSelectionToActive()
		m.scroll = 0
	case followGlobal:
		if hasLocal {
			m.mode = followLocal
			m.preferGlobal = false
			m.selectByName(bp, bpr)
			m.scroll = 0
		} else {
			m.mode = followPinned
		}
	case followPinned:
		if hasLocal {
			m.mode = followLocal
			m.preferGlobal = false
			m.selectByName(bp, bpr)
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
	if m.state == nil || len(m.state.Profiles) == 0 {
		m.profileIdx = 0
		m.projectIdx = 0
		return
	}
	if m.state.ActiveProfile != "" {
		if m.selectByName(m.state.ActiveProfile, m.state.ActiveProject) {
			return
		}
	}
	m.clampSelection()
}

func (m *model) selectByName(profileName, projectName string) bool {
	if m.state == nil {
		return false
	}
	for i, prof := range m.state.Profiles {
		if prof.Name == profileName {
			m.profileIdx = i
			for j, proj := range prof.Projects {
				if proj.Name == projectName {
					m.projectIdx = j
					return true
				}
			}
			m.projectIdx = 0
			return true
		}
	}
	return false
}

func (m *model) clampSelection() {
	if m.state == nil || len(m.state.Profiles) == 0 {
		m.profileIdx = 0
		m.projectIdx = 0
		return
	}
	if m.profileIdx < 0 || m.profileIdx >= len(m.state.Profiles) {
		m.profileIdx = 0
	}
	projs := m.state.Profiles[m.profileIdx].Projects
	if len(projs) == 0 {
		m.projectIdx = 0
	} else if m.projectIdx < 0 || m.projectIdx >= len(projs) {
		m.projectIdx = 0
	}
}

func (m *model) currentSelection() (*store.Profile, *store.Project) {
	if m.state == nil || len(m.state.Profiles) == 0 {
		return nil, nil
	}
	m.clampSelection()
	prof := &m.state.Profiles[m.profileIdx]
	if len(prof.Projects) == 0 {
		return prof, nil
	}
	return prof, &prof.Projects[m.projectIdx]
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

	if m.state == nil || len(m.state.Profiles) == 0 {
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
		styleProjectTitle.Render("Waiting for agent updates..."),
		"",
		styleFooter.Render("Agent quick start:"),
		styleTodoBullet.Render(`pace plan personal/app --start "First step"`),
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
	prof, proj := m.currentSelection()

	// Top bar: profile pills + live indicator
	badge := m.followBadge()
	badgeW := lipgloss.Width(badge)
	tabsBudget := maxInt(8, innerW-badgeW-1)
	tabs := m.renderProfileTabs(tabsBudget)
	topBar := joinLeftRight(tabs, badge, innerW)
	sep := styleDivider.Render(strings.Repeat("─", innerW))

	// Project header
	var projHeader string
	if proj != nil {
		projHeader = m.renderProjectHeader(proj, innerW, false, "")
	} else if prof != nil {
		projHeader = styleFooter.Render(fmt.Sprintf("%s / (no projects)", prof.Name))
	}

	// Footer lines
	otherLine := m.renderOtherProjectsLine(prof, proj, innerW)
	keyHints := truncateVisual("tab prof · h/l proj · f follow · c done · q quit", innerW)
	footer := styleFooter.Render(keyHints)

	// Calculate remaining height for task list
	// topBar(1) + sep(1) + projHeader(1) + blank(1) + footer(1) + optional otherLine(1)
	reserved := 5
	if otherLine != "" {
		reserved++
	}
	bodyHeight := maxInt(3, h-reserved)

	var body string
	if proj != nil {
		body = m.renderTodoList(prof.Name, proj, innerW, bodyHeight, true)
	} else {
		body = styleFooter.Render("(empty)")
	}

	parts := []string{topBar, sep, projHeader, "", body}
	if otherLine != "" {
		parts = append(parts, otherLine)
	}
	parts = append(parts, footer)

	return lipgloss.NewStyle().Padding(0, 1).Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

func (m model) renderWide(w, h int) string {
	innerW := maxInt(60, w-2)
	prof, proj := m.currentSelection()

	// Top header bar
	title := styleBrand.Render("PACE")
	if prof != nil && proj != nil {
		title += styleFooter.Render(fmt.Sprintf("  %s / %s", prof.Name, proj.Name))
	}
	topBar := joinLeftRight(title, m.followBadge(), innerW)
	topSep := styleDivider.Render(strings.Repeat("─", innerW))

	footerText := "↑↓ scroll · h/l project · tab profile · c toggle done · f follow · q quit"
	bottomSep := styleDivider.Render(strings.Repeat("─", innerW))
	footer := styleFooter.Render(truncateVisual(footerText, innerW))

	contentH := maxInt(5, h-4)
	leftW := sidebarWidth
	rightW := maxInt(30, innerW-leftW-3)

	// Sidebar
	sidebarLines := m.renderSidebar(leftW, contentH)
	sidebarBox := lipgloss.NewStyle().Width(leftW).Height(contentH).Render(sidebarLines)

	// Vertical divider
	vBarLines := make([]string, contentH)
	for i := range vBarLines {
		vBarLines[i] = styleDivider.Render(" │ ")
	}
	vBar := strings.Join(vBarLines, "\n")

	// Main pane
	var mainContent string
	if proj != nil {
		header := m.renderProjectHeader(proj, rightW, true, prof.Name)
		listH := maxInt(2, contentH-2)
		list := m.renderTodoList(prof.Name, proj, rightW, listH, false)
		mainContent = lipgloss.JoinVertical(lipgloss.Left, header, "", list)
	} else if prof != nil {
		mainContent = styleFooter.Render(fmt.Sprintf("Profile %q has no projects yet.", prof.Name))
	}
	mainBox := lipgloss.NewStyle().Width(rightW).Height(contentH).Render(mainContent)

	middle := lipgloss.JoinHorizontal(lipgloss.Top, sidebarBox, vBar, mainBox)

	return lipgloss.NewStyle().Padding(0, 1).Render(
		lipgloss.JoinVertical(lipgloss.Left, topBar, topSep, middle, bottomSep, footer),
	)
}

func (m model) renderProfileTabs(maxW int) string {
	var parts []string
	used := 0
	for i, prof := range m.state.Profiles {
		var rendered string
		if i == m.profileIdx {
			rendered = styleTabActive.Render(prof.Name)
		} else {
			rendered = styleTabInactive.Render(prof.Name)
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

func (m model) renderProjectHeader(proj *store.Project, width int, showProfilePrefix bool, profileName string) string {
	_, _, _, done := proj.Counts()
	total := len(proj.Todos)

	name := proj.Name
	if showProfilePrefix && profileName != "" {
		name = profileName + " / " + proj.Name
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
	left := styleProjectTitle.Render(truncateVisual(name, leftBudget))
	return joinLeftRight(left, right, width)
}

func (m model) renderSidebar(width, height int) string {
	var lines []string
	for i, prof := range m.state.Profiles {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, styleSidebarProfile.Render(truncateVisual(strings.ToUpper(prof.Name), width)))
		if len(prof.Projects) == 0 {
			lines = append(lines, styleFooter.Render("  (empty)"))
			continue
		}
		for j, proj := range prof.Projects {
			doing, blocked, _, done := proj.Counts()
			total := len(proj.Todos)
			selected := i == m.profileIdx && j == m.projectIdx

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
			name := truncateVisual(proj.Name, nameBudget)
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
	prof, proj := m.currentSelection()
	reserved := 5
	if m.renderOtherProjectsLine(prof, proj, innerW) != "" {
		reserved++
	}
	return innerW, maxInt(3, h-reserved), true
}

func (m model) maxScroll() int {
	prof, proj := m.currentSelection()
	if prof == nil || proj == nil || len(proj.Todos) == 0 {
		return 0
	}
	listW, listH, compact := m.viewportMetrics()
	lines := m.buildTodoLines(prof.Name, proj, listW, compact)
	if len(lines) > listH && listW > 12 {
		// Recompute with 2-column scrollbar gutter so wrapping stays exact.
		lines = m.buildTodoLines(prof.Name, proj, listW-2, compact)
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

func (m model) buildTodoLines(profileName string, proj *store.Project, width int, compact bool) []string {
	var doingItems, blockedItems, todoItems, doneItems []store.Todo
	for _, td := range proj.Todos {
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
		return m.state.LastEvent.Profile == profileName &&
			m.state.LastEvent.Project == proj.Name &&
			m.flashTodoID == id
	}

	var lines []string

	// DOING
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

	// BLOCKED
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

	// TODO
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

	// DONE
	if len(doneItems) > 0 {
		if compact {
			if len(doingItems) > 0 || len(blockedItems) > 0 || len(todoItems) > 0 {
				lines = append(lines, styleDivider.Render(strings.Repeat("─", maxInt(1, width))))
			}
		} else {
			lines = append(lines, styleSectionHeader.Render(fmt.Sprintf("DONE (%d)", len(doneItems))))
		}

		// Most recent (highest ID) first so the latest completed task is always right at the top of DONE.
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

func (m model) renderTodoList(profileName string, proj *store.Project, width, height int, compact bool) string {
	if len(proj.Todos) == 0 {
		return styleFooter.Render("No todos in this project yet.")
	}

	lines := m.buildTodoLines(profileName, proj, width, compact)
	showScrollbar := len(lines) > height && width > 12
	contentW := width
	if showScrollbar {
		contentW = width - 2
		lines = m.buildTodoLines(profileName, proj, contentW, compact)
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

	// Pad to height so footer stays anchored at bottom cleanly.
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

func (m model) renderOtherProjectsLine(prof *store.Profile, active *store.Project, width int) string {
	if prof == nil || len(prof.Projects) <= 1 {
		return ""
	}
	var items []string
	for _, p := range prof.Projects {
		if active != nil && p.Name == active.Name {
			continue
		}
		_, _, _, done := p.Counts()
		items = append(items, fmt.Sprintf("%s %d/%d", p.Name, done, len(p.Todos)))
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
