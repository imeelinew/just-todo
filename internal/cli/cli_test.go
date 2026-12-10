package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/imeelinew/pace/internal/store"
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
			t.Fatalf("pace %v failed (%d): %s", args, code, errBuf.String())
		}
		return out.String()
	}

	// Mixed-state plan prints 1-line summary by default
	out := run("plan", "kit/settings-redesign", "[x] Build store", "[~] Build CLI", "Build TUI")
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("expected 1-line write output, got:\n%s", out)
	}
	if !strings.Contains(out, "1/3 done") || !strings.Contains(out, "doing #2 Build CLI") || !strings.Contains(out, "next #3 Build TUI") {
		t.Fatalf("unexpected plan output:\n%s", out)
	}

	// Block with optional reason
	out = run("block", "3", "等待设计确认")
	if !strings.Contains(out, "blocked #3 Build TUI (等待设计确认)") {
		t.Fatalf("unexpected block output:\n%s", out)
	}

	// Verbose flag prints full snapshot
	out = run("add", "Write docs", "-v")
	if !strings.Contains(out, "▲ #3 Build TUI (等待设计确认)") || !strings.Contains(out, "○ #4 Write docs") {
		t.Fatalf("unexpected verbose add output:\n%s", out)
	}

	// Next advances #2 -> done, #4 -> doing (#3 stays blocked!)
	out = run("next")
	if !strings.Contains(out, "2/4 done") || !strings.Contains(out, "doing #4 Write docs") || !strings.Contains(out, "blocked #3") {
		t.Fatalf("unexpected next output:\n%s", out)
	}

	// Unblocking #3 clears reason
	out = run("doing", "3", "-v")
	if strings.Contains(out, "等待设计确认") || !strings.Contains(out, "● #3 Build TUI") {
		t.Fatalf("expected reason cleared on doing, got:\n%s", out)
	}

	// Status shows full list
	out = run("status")
	if !strings.Contains(out, "[kit/settings-redesign] 2/4 done") {
		t.Fatalf("unexpected status output:\n%s", out)
	}

	// List all
	out = run("ls")
	if !strings.Contains(out, "kit/") || !strings.Contains(out, "settings-redesign") {
		t.Fatalf("unexpected ls output:\n%s", out)
	}
}
