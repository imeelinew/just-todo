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
		added, err := s.AddTodos("kit", "settings-redesign", []string{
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
		blocked, err := s.BlockTodos("kit", "settings-redesign", []int{3}, "等待发布窗口")
		if err != nil {
			return err
		}
		if len(blocked) != 1 || blocked[0].Reason != "等待发布窗口" {
			t.Fatalf("unexpected blocked: %+v", blocked)
		}
		oneLine := s.FormatOneLine("kit", "settings-redesign")
		if !strings.Contains(oneLine, "doing #2 Build") || !strings.Contains(oneLine, "blocked #3 Deploy (等待发布窗口)") || !strings.Contains(oneLine, "next #4 Ship") {
			t.Fatalf("unexpected oneLine: %q", oneLine)
		}
		changed, _, err := s.SetStatus("kit", "settings-redesign", []int{3}, StatusDoing, false)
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
		comp, started, err := s.AdvanceNext("kit", "settings-redesign")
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

	// Git-root project-level auto-binding from a nested subdirectory
	repoRoot := filepath.Join(dir, "repo")
	subDir := filepath.Join(repoRoot, "pkg", "sub")
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = st.Update(func(s *State) error {
		bound, err := s.BindDir(subDir, "work", "api-v1")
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
	proj, tr, err := loaded.ResolveTarget("", "", repoRoot)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if proj != "work" || tr != "api-v1" {
		t.Fatalf("expected work/api-v1, got %s/%s", proj, tr)
	}

	// Concurrent writes with flock
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.Update(func(s *State) error {
				_, err := s.AddTodos("work", "api-v1", []string{"Concurrent item"}, false, false)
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
	_, apiTrack := final.FindTrack("work", "api-v1")
	if apiTrack == nil || len(apiTrack.Todos) != 12 {
		t.Fatalf("expected 12 concurrent todos, got %+v", apiTrack)
	}
}

func TestV1AutoMigration(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	v1JSON := `{
  "version": 1,
  "active_profile": "kit",
  "active_project": "release-0.7.0",
  "bindings": {
    "/Users/eli/Work/app": "work/miniapp"
  },
  "profiles": [
    {
      "name": "kit",
      "projects": [
        {
          "name": "release-0.7.0",
          "next_id": 2,
          "updated_at": 1000,
          "todos": [{"id": 1, "title": "Ship release", "status": "doing"}]
        }
      ]
    },
    {
      "name": "work",
      "projects": [
        {
          "name": "miniapp",
          "next_id": 2,
          "updated_at": 900,
          "todos": [{"id": 1, "title": "Deploy prod", "status": "blocked", "reason": "waiting"}]
        }
      ]
    }
  ],
  "last_event": {
    "seq": 5,
    "profile": "kit",
    "project": "release-0.7.0",
    "todo_id": 1,
    "action": "doing",
    "at": 1000
  }
}`
	if err := os.WriteFile(st.StatePath, []byte(v1JSON), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := st.Load()
	if err != nil {
		t.Fatalf("load v1: %v", err)
	}
	if s.Version != CurrentVersion || s.ActiveProject != "kit" || s.ActiveTrack != "release-0.7.0" {
		t.Fatalf("unexpected migrated header: %+v", s)
	}
	if len(s.Projects) != 2 {
		t.Fatalf("expected 2 migrated projects, got %d", len(s.Projects))
	}
	// Legacy project/track binding continues to resolve seamlessly
	p, tr, err := s.ResolveTarget("", "", "/Users/eli/Work/app/src")
	if err != nil || p != "work" || tr != "miniapp" {
		t.Fatalf("expected legacy binding work/miniapp, got %s/%s (err=%v)", p, tr, err)
	}
}
