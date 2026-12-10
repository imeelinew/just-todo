package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/imeelinew/pace/internal/store"
)

func TestTUIRenderNarrowAndWide(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("personal", "pace", []string{
		"[x] Design store",
		"[~] Build CLI",
		"Build TUI",
		"Deploy prod",
	}, true, false)
	_, _ = s.BlockTodos("personal", "pace", []int{4}, "等待发布确认")
	_, _ = s.AddTodos("work", "api", []string{"Fix auth"}, false, false)

	m := model{
		state:  s,
		mode:   followGlobal,
		width:  44,
		height: 20,
	}
	m.initFollowTarget()

	narrow := m.View()
	if !strings.Contains(narrow, "LIVE") || !strings.Contains(narrow, "api") {
		t.Fatalf("unexpected narrow render:\n%s", narrow)
	}

	m.selectByName("personal", "pace")
	m.width = 100
	m.height = 24
	wide := m.View()
	if !strings.Contains(wide, "PACE") || !strings.Contains(wide, "BLOCKED") || !strings.Contains(wide, "等待发布确认") {
		t.Fatalf("unexpected wide render:\n%s", wide)
	}
}

func TestTUILocalBindingDoesNotJumpOnOtherRepoUpdates(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("work", "miniapp", []string{"[~] 联调小程序"}, true, false)
	_, _ = s.BindDir("/tmp/repo-miniapp", "work", "miniapp")
	// Later, another repo becomes globally active
	_, _ = s.AddTodos("personal", "pace", []string{"[~] 写看板"}, true, false)
	_, _ = s.BindDir("/tmp/repo-pace", "personal", "pace")

	// Open TUI inside /tmp/repo-miniapp/src
	m := model{
		cwd:     "/tmp/repo-miniapp/src",
		state:   s,
		lastSeq: s.LastEvent.Seq,
		width:   50,
		height:  20,
	}
	m.initFollowTarget()

	if m.mode != followLocal {
		t.Fatalf("expected followLocal mode, got %v", m.mode)
	}
	prof, proj := m.currentSelection()
	if prof == nil || proj == nil || prof.Name != "work" || proj.Name != "miniapp" {
		t.Fatalf("expected work/miniapp, got %v/%v", prof, proj)
	}
	if !strings.Contains(m.View(), "LOCAL") || !strings.Contains(m.View(), "miniapp") {
		t.Fatalf("expected LOCAL badge and miniapp in view:\n%s", m.View())
	}

	// Simulate an agent in personal/pace mutating state
	_, _ = s.AddTodos("personal", "pace", []string{"另一个仓库的新任务"}, false, false)
	nextModel, _ := m.Update(stateReloadMsg{state: s})
	updated := nextModel.(model)

	prof, proj = updated.currentSelection()
	if prof.Name != "work" || proj.Name != "miniapp" {
		t.Fatalf("pane jumped away to %s/%s on unrelated repo event", prof.Name, proj.Name)
	}
	if updated.flashActive {
		t.Fatalf("pane should not flash for unrelated repo event")
	}

	// Now simulate an agent updating work/miniapp itself -> should flash!
	_, _ = s.AddTodos("work", "miniapp", []string{"本仓库新任务"}, false, false)
	nextModel, _ = updated.Update(stateReloadMsg{state: s})
	updated = nextModel.(model)
	if !updated.flashActive {
		t.Fatalf("expected flash when bound project itself updates")
	}
}

func TestWrapWordsCJK(t *testing.T) {
	lines := wrapWords("实现全局并发存储与文件锁机制并在窄屏下自动换行", 16)
	if len(lines) < 3 {
		t.Fatalf("expected CJK text to wrap cleanly across >=3 lines, got %v", lines)
	}
	joined := strings.Join(lines, "")
	if joined != "实现全局并发存储与文件锁机制并在窄屏下自动换行" {
		t.Fatalf("wrap dropped characters: got %q", joined)
	}
}

func TestMouseWheelScrollAndClamping(t *testing.T) {
	s := store.NewEmptyState()
	var titles []string
	titles = append(titles, "[~] Active task at top")
	for i := 1; i <= 20; i++ {
		titles = append(titles, fmt.Sprintf("[x] Completed item %d", i))
	}
	_, _ = s.AddTodos("kit", "paste-redesign", titles, false, false)

	m := model{
		state:       s,
		mode:        followGlobal,
		showAllDone: true,
		width:       100,
		height:      16,
	}
	m.initFollowTarget()

	// At scroll=0, active task and scrollbar thumb must both appear
	viewTop := m.View()
	if !strings.Contains(viewTop, "Active task at top") || !strings.Contains(viewTop, "┃") {
		t.Fatalf("expected top active task and scrollbar:\n%s", viewTop)
	}

	// Wheel down moves by lazygit default (2 lines)
	nextM, _ := m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	m = nextM.(model)
	if m.scroll != mouseScrollLines {
		t.Fatalf("expected scroll=%d after wheel down, got %d", mouseScrollLines, m.scroll)
	}

	// Repeated wheel down clamps tightly to maxScroll (no overshoot)
	maxS := m.maxScroll()
	for i := 0; i < 40; i++ {
		nextM, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
		m = nextM.(model)
	}
	if m.scroll != maxS {
		t.Fatalf("expected scroll clamped at maxScroll=%d, got %d", maxS, m.scroll)
	}

	// Single wheel up responds immediately from bottom
	nextM, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	m = nextM.(model)
	if m.scroll != maxS-mouseScrollLines {
		t.Fatalf("expected immediate scroll up to %d, got %d", maxS-mouseScrollLines, m.scroll)
	}
}
