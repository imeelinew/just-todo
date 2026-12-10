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
	_, _ = s.AddTodos("kit", "settings-redesign", []string{
		"[x] Design store",
		"[~] Build CLI",
		"Build TUI",
		"Deploy prod",
	}, true, false)
	_, _ = s.BlockTodos("kit", "settings-redesign", []int{4}, "等待发布确认")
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

	m.selectByName("kit", "settings-redesign")
	m.width = 100
	m.height = 24
	wide := m.View()
	if !strings.Contains(wide, "PACE") || !strings.Contains(wide, "BLOCKED") || !strings.Contains(wide, "等待发布确认") {
		t.Fatalf("unexpected wide render:\n%s", wide)
	}
}

func TestTUILocalProjectFollowsNewTracksAndIgnoresOtherRepos(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("kit", "settings-redesign", []string{"[~] 重构设置页"}, true, false)
	_, _ = s.BindDir("/tmp/repo-kit", "kit", "settings-redesign")
	// Another repo becomes globally active
	_, _ = s.AddTodos("work", "miniapp", []string{"[~] 联调小程序"}, true, false)
	_, _ = s.BindDir("/tmp/repo-miniapp", "work", "miniapp")

	// Open TUI inside /tmp/repo-kit/Sources
	m := model{
		cwd:     "/tmp/repo-kit/Sources",
		state:   s,
		lastSeq: s.LastEvent.Seq,
		width:   60,
		height:  20,
	}
	m.initFollowTarget()

	if m.mode != followLocal {
		t.Fatalf("expected followLocal mode, got %v", m.mode)
	}
	proj, tr := m.currentSelection()
	if proj == nil || tr == nil || proj.Name != "kit" || tr.Name != "settings-redesign" {
		t.Fatalf("expected kit/settings-redesign, got %v/%v", proj, tr)
	}

	// Unrelated repo updates -> pane must NOT jump or flash
	_, _ = s.AddTodos("work", "miniapp", []string{"另一个仓库的新任务"}, false, false)
	nextModel, _ := m.Update(stateReloadMsg{state: s})
	updated := nextModel.(model)
	proj, tr = updated.currentSelection()
	if proj.Name != "kit" || tr.Name != "settings-redesign" {
		t.Fatalf("pane jumped away to %s/%s on unrelated repo event", proj.Name, tr.Name)
	}
	if updated.flashActive {
		t.Fatalf("pane should not flash for unrelated repo event")
	}

	// New track created inside the SAME project `kit` -> pane auto-follows kit/v0.8 and flashes!
	_, _ = s.AddTodos("kit", "v0.8", []string{"[~] 准备 0.8 发版"}, true, false)
	nextModel, _ = updated.Update(stateReloadMsg{state: s})
	updated = nextModel.(model)
	proj, tr = updated.currentSelection()
	if proj.Name != "kit" || tr.Name != "v0.8" {
		t.Fatalf("expected auto-follow to kit/v0.8, got %s/%s", proj.Name, tr.Name)
	}
	if !updated.flashActive {
		t.Fatalf("expected flash when new track in bound project updates")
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

	viewTop := m.View()
	if !strings.Contains(viewTop, "Active task at top") || !strings.Contains(viewTop, "┃") {
		t.Fatalf("expected top active task and scrollbar:\n%s", viewTop)
	}

	nextM, _ := m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	m = nextM.(model)
	if m.scroll != mouseScrollLines {
		t.Fatalf("expected scroll=%d after wheel down, got %d", mouseScrollLines, m.scroll)
	}

	maxS := m.maxScroll()
	for i := 0; i < 40; i++ {
		nextM, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
		m = nextM.(model)
	}
	if m.scroll != maxS {
		t.Fatalf("expected scroll clamped at maxScroll=%d, got %d", maxS, m.scroll)
	}

	nextM, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	m = nextM.(model)
	if m.scroll != maxS-mouseScrollLines {
		t.Fatalf("expected immediate scroll up to %d, got %d", maxS-mouseScrollLines, m.scroll)
	}
}
