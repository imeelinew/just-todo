package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestStoreLifecycleAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// Plan with --start
	_, err = st.Update(func(s *State) error {
		added, err := s.AddTodos("personal", "just-todo", []string{"Design", "Build", "Ship"}, true, false)
		if err != nil {
			return err
		}
		if len(added) != 3 || added[0].Status != StatusDoing || added[1].Status != StatusTodo {
			t.Fatalf("unexpected added: %+v", added)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("plan update: %v", err)
	}

	// AdvanceNext
	_, err = st.Update(func(s *State) error {
		comp, started, err := s.AdvanceNext("personal", "just-todo")
		if err != nil {
			return err
		}
		if len(comp) != 1 || comp[0].ID != 1 {
			t.Fatalf("expected #1 completed, got %+v", comp)
		}
		if started == nil || started.ID != 2 {
			t.Fatalf("expected #2 started, got %+v", started)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("advance: %v", err)
	}

	// Directory binding & longest-prefix resolution
	repoRoot := filepath.Join(dir, "repo")
	subDir := filepath.Join(repoRoot, "pkg", "sub")
	_, err = st.Update(func(s *State) error {
		return s.BindDir(repoRoot, "work", "api")
	})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}

	loaded, err := st.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	prof, proj, err := loaded.ResolveTarget("", "", subDir)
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
