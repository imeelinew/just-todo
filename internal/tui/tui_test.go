package tui

import (
	"strings"
	"testing"

	"github.com/imeelinew/just-todo/internal/store"
)

func TestTUIRenderNarrowAndWide(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("personal", "just-todo", []string{
		"[x] Design store",
		"[~] Build CLI",
		"Build TUI",
		"Deploy prod",
	}, true, false)
	_, _ = s.BlockTodos("personal", "just-todo", []int{4}, "等待发布确认")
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

	m.selectByName("personal", "just-todo")
	m.width = 100
	m.height = 24
	wide := m.View()
	if !strings.Contains(wide, "JUST-TODO") || !strings.Contains(wide, "BLOCKED") || !strings.Contains(wide, "等待发布确认") {
		t.Fatalf("unexpected wide render:\n%s", wide)
	}
}

func TestTUILocalBindingDoesNotJumpOnOtherRepoUpdates(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("work", "miniapp", []string{"[~] 联调小程序"}, true, false)
	_, _ = s.BindDir("/tmp/repo-miniapp", "work", "miniapp")
	// Later, another repo becomes globally active
	_, _ = s.AddTodos("personal", "just-todo", []string{"[~] 写看板"}, true, false)
	_, _ = s.BindDir("/tmp/repo-jt", "personal", "just-todo")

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

	// Simulate an agent in personal/just-todo mutating state
	_, _ = s.AddTodos("personal", "just-todo", []string{"另一个仓库的新任务"}, false, false)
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
