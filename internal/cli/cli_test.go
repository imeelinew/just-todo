package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/imeelinew/just-todo/internal/store"
)

func TestCLIFlow(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Run(st, args, &out, &errBuf)
		if code != 0 {
			t.Fatalf("jt %v failed (%d): %s", args, code, errBuf.String())
		}
		return out.String()
	}

	// Plan with flags AFTER positional args (flexible arg parsing)
	out := run("plan", "personal/just-todo", "Build store", "Build CLI", "Build TUI", "--start")
	if !strings.Contains(out, "● #1 Build store") || !strings.Contains(out, "○ #2 Build CLI") {
		t.Fatalf("unexpected plan output:\n%s", out)
	}

	// Next advances #1 -> done, #2 -> doing
	out = run("next")
	if !strings.Contains(out, "✓ #1 Build store") || !strings.Contains(out, "● #2 Build CLI") {
		t.Fatalf("unexpected next output:\n%s", out)
	}

	// Done with --next flag after ID
	out = run("done", "2", "--next")
	if !strings.Contains(out, "● #3 Build TUI") || !strings.Contains(out, "2/3 done") {
		t.Fatalf("unexpected done --next output:\n%s", out)
	}

	// Add new task and rename it
	out = run("add", "Write docs")
	if !strings.Contains(out, "○ #4 Write docs") {
		t.Fatalf("unexpected add output:\n%s", out)
	}
	out = run("rename", "4", "Write README")
	if !strings.Contains(out, "○ #4 Write README") {
		t.Fatalf("unexpected rename output:\n%s", out)
	}

	// List all
	out = run("ls")
	if !strings.Contains(out, "personal/") || !strings.Contains(out, "just-todo") {
		t.Fatalf("unexpected ls output:\n%s", out)
	}
}
