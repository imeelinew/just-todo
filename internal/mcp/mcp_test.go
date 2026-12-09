package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/imeelinew/just-todo/internal/store"
)

func TestMCPStdioRoundTrip(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"jt_plan","arguments":{"target":"work/demo","titles":["One","Two"],"start_first":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"jt_update","arguments":{"action":"next"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeStdio(st, strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses (notification skipped), got %d:\n%s", len(lines), out.String())
	}

	var resp4 struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &resp4); err != nil {
		t.Fatalf("unmarshal resp4: %v", err)
	}
	text := resp4.Result.Content[0].Text
	if !strings.Contains(text, "✓ #1 One") || !strings.Contains(text, "● #2 Two") {
		t.Fatalf("unexpected MCP update result:\n%s", text)
	}
}
