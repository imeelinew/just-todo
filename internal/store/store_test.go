package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestStoreLifecycleAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// Mixed-state plan initialization
	_, err = st.Update(func(s *State) error {
		added, err := s.AddTodos("personal", "just-todo", []string{
			"[x] Design",
			"[~] Build",
			"[!] Deploy",
			"Ship",
		}, true, false)
		if err != nil {
			return err
		}
		if len(added) != 4 ||
			added[0].Status != StatusDone ||
			added[1].Status != StatusDoing ||
			added[2].Status != StatusBlocked ||
			added[3].Status != StatusTodo {
			t.Fatalf("unexpected mixed-state added: %+v", added)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("plan update: %v", err)
	}

	// Block with reason, then clear reason when unblocked
	_, err = st.Update(func(s *State) error {
		blocked, err := s.BlockTodos("personal", "just-todo", []int{3}, "等待发布窗口")
		if err != nil {
			return err
		}
		if len(blocked) != 1 || blocked[0].Reason != "等待发布窗口" {
			t.Fatalf("unexpected blocked: %+v", blocked)
		}
		oneLine := s.FormatOneLine("personal", "just-todo")
		if !strings.Contains(oneLine, "doing #2 Build") || !strings.Contains(oneLine, "blocked #3 Deploy (等待发布窗口)") || !strings.Contains(oneLine, "next #4 Ship") {
			t.Fatalf("unexpected oneLine: %q", oneLine)
		}
		// Unblocking clears reason automatically
		changed, _, err := s.SetStatus("personal", "just-todo", []int{3}, StatusDoing, false)
		if err != nil {
			return err
		}
		if changed[0].Reason != "" {
			t.Fatalf("expected reason cleared on unblock, got %q", changed[0].Reason)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("block/unblock: %v", err)
	}

	// AdvanceNext completes doing items (#2 and #3) and starts #4
	_, err = st.Update(func(s *State) error {
		comp, started, err := s.AdvanceNext("personal", "just-todo")
		if err != nil {
			return err
		}
		if len(comp) != 2 {
			t.Fatalf("expected 2 completed, got %+v", comp)
		}
		if started == nil || started.ID != 4 {
			t.Fatalf("expected #4 started, got %+v", started)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("advance: %v", err)
	}

	// Git-root auto-binding from a nested subdirectory
	repoRoot := filepath.Join(dir, "repo")
	subDir := filepath.Join(repoRoot, "pkg", "sub")
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = st.Update(func(s *State) error {
		bound, err := s.BindDir(subDir, "work", "api")
		if err != nil {
			return err
		}
		if bound != repoRoot {
			t.Fatalf("expected bound to git root %q, got %q", repoRoot, bound)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}

	loaded, err := st.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Resolve from repo root works even though --bind was run from pkg/sub!
	prof, proj, err := loaded.ResolveTarget("", "", repoRoot)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if prof != "work" || proj != "api" {
		t.Fatalf("expected work/api, got %s/%s", prof, proj)
	}

	// Concurrent writes with flock
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.Update(func(s *State) error {
				_, err := s.AddTodos("work", "api", []string{"Concurrent item"}, false, false)
				return err
			})
			if err != nil {
				t.Errorf("concurrent add: %v", err)
			}
		}()
	}
	wg.Wait()

	final, err := st.Load()
	if err != nil {
		t.Fatalf("final load: %v", err)
	}
	_, apiProj := final.FindProject("work", "api")
	if apiProj == nil || len(apiProj.Todos) != 12 {
		t.Fatalf("expected 12 concurrent todos, got %+v", apiProj)
	}
}
