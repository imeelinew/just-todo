package tui

import (
	"strings"
	"testing"

	"github.com/imeelinew/just-todo/internal/store"
)

func TestTUIRenderNarrowAndWide(t *testing.T) {
	s := store.NewEmptyState()
	_, _ = s.AddTodos("personal", "just-todo", []string{
		"Design store",
		"Build CLI",
		"Build TUI",
		"Add Rex hook",
	}, true, false)
	_, _, _ = s.AdvanceNext("personal", "just-todo")
	_, _ = s.AddTodos("work", "api", []string{"Fix auth"}, false, false)

	m := model{
		state:      s,
		autoFollow: true,
		width:      44,
		height:     20,
	}
	m.syncSelectionToActive()

	narrow := m.View()
	if !strings.Contains(narrow, "LIVE") || !strings.Contains(narrow, "api") {
		t.Fatalf("unexpected narrow render:\n%s", narrow)
	}

	m.width = 100
	m.height = 24
	wide := m.View()
	if !strings.Contains(wide, "JUST-TODO") || !strings.Contains(wide, "PERSONAL") || !strings.Contains(wide, "WORK") {
		t.Fatalf("unexpected wide render:\n%s", wide)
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
