package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/imeelinew/just-todo/internal/rex"
	"github.com/imeelinew/just-todo/internal/store"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "just-todo"
	serverVersion   = "0.2.0"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func ServeStdio(st *store.Store, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := handleRequest(st, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleRequest(st *store.Store, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    serverName,
					"version": serverVersion,
				},
			},
		}
	case "ping":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": listTools(),
			},
		}
	case "tools/call":
		return handleToolCall(st, req.ID, req.Params)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func listTools() []toolDef {
	return []toolDef{
		{
			Name:        "jt_status",
			Description: "Inspect the current just-todo board. Omit target to list all profiles/projects, or pass profile/project to view its todos.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Optional profile/project target (e.g. work/api).",
					},
				},
			},
		},
		{
			Name:        "jt_plan",
			Description: "Bulk-add todo titles to a profile/project (auto-creating them if needed). Supports optional status prefixes: [x] done, [~] doing, [!] blocked.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"titles"},
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Target profile/project (e.g. personal/just-todo). Optional if bound or active.",
					},
					"titles": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Ordered list of concise todo titles in the user's conversation language. Optional prefixes: [x] done, [~] doing, [!] blocked.",
					},
					"start_first": map[string]any{
						"type":        "boolean",
						"description": "Mark the first pending item as doing if nothing is doing yet.",
					},
					"replace": map[string]any{
						"type":        "boolean",
						"description": "Replace existing todos in the project.",
					},
				},
			},
		},
		{
			Name:        "jt_update",
			Description: "Update todos in a project. Actions: next (finish current doing & start next todo), add, doing, block, done, todo, rename, rm, clear_done.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action"},
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"next", "add", "doing", "block", "done", "todo", "rename", "rm", "clear_done"},
					},
					"target": map[string]any{
						"type":        "string",
						"description": "Optional profile/project target.",
					},
					"ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "integer"},
						"description": "Todo IDs for doing/block/done/todo/rm/rename.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Todo title for add or rename.",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Optional ephemeral blocker reason when action=block.",
					},
					"advance_next": map[string]any{
						"type":        "boolean",
						"description": "When action=done, also start the next pending todo.",
					},
				},
			},
		},
		{
			Name:        "jt_open",
			Description: "Idempotently open the live just-todo TUI HUD in a Rex side pane beside the current pane.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"direction": map[string]any{
						"type": "string",
						"enum": []string{"right", "left", "above", "below"},
					},
					"ratio": map[string]any{
						"type":        "integer",
						"description": "Pane size percentage (15-80, default 30).",
					},
				},
			},
		},
	}
}

func handleToolCall(st *store.Store, id json.RawMessage, rawParams json.RawMessage) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32602, Message: "invalid tool call params"},
		}
	}

	text, err := dispatchTool(st, params.Name, params.Arguments)
	if err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			},
		}
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		},
	}
}

func dispatchTool(st *store.Store, name string, rawArgs json.RawMessage) (string, error) {
	cwd, _ := os.Getwd()
	envTarget := strings.TrimSpace(os.Getenv("JT_PROJECT"))

	switch name {
	case "jt_status":
		var args struct {
			Target string `json:"target"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		s, err := st.Load()
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(args.Target) != "" {
			prof, proj, err := s.ResolveTarget(args.Target, envTarget, cwd)
			if err != nil {
				return "", err
			}
			return s.FormatCompact(prof, proj), nil
		}
		if len(s.Profiles) == 0 {
			return "(no profiles yet)", nil
		}
		var b strings.Builder
		for _, prof := range s.Profiles {
			fmt.Fprintf(&b, "%s/\n", prof.Name)
			for _, proj := range prof.Projects {
				_, _, _, done := proj.Counts()
				fmt.Fprintf(&b, "  %s (%d/%d)\n", proj.Name, done, len(proj.Todos))
			}
		}
		if s.ActiveProfile != "" && s.ActiveProject != "" {
			b.WriteString("\n")
			b.WriteString(s.FormatCompact(s.ActiveProfile, s.ActiveProject))
		}
		return b.String(), nil

	case "jt_plan":
		var args struct {
			Target     string   `json:"target"`
			Titles     []string `json:"titles"`
			StartFirst bool     `json:"start_first"`
			Replace    bool     `json:"replace"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "", err
		}
		var prof, proj string
		updated, err := st.Update(func(s *store.State) error {
			var err error
			prof, proj, err = s.ResolveTarget(args.Target, envTarget, cwd)
			if err != nil {
				return err
			}
			_, err = s.AddTodos(prof, proj, args.Titles, args.StartFirst, args.Replace)
			return err
		})
		if err != nil {
			return "", err
		}
		return updated.FormatOneLine(prof, proj), nil

	case "jt_update":
		var args struct {
			Action      string `json:"action"`
			Target      string `json:"target"`
			IDs         []int  `json:"ids"`
			Title       string `json:"title"`
			Reason      string `json:"reason"`
			AdvanceNext bool   `json:"advance_next"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "", err
		}
		var prof, proj string
		updated, err := st.Update(func(s *store.State) error {
			var err error
			prof, proj, err = s.ResolveTarget(args.Target, envTarget, cwd)
			if err != nil {
				return err
			}
			switch args.Action {
			case "next":
				_, _, err = s.AdvanceNext(prof, proj)
			case "add":
				_, err = s.AddTodos(prof, proj, []string{args.Title}, false, false)
			case "doing":
				_, _, err = s.SetStatus(prof, proj, args.IDs, store.StatusDoing, false)
			case "block":
				_, err = s.BlockTodos(prof, proj, args.IDs, args.Reason)
			case "done":
				_, _, err = s.SetStatus(prof, proj, args.IDs, store.StatusDone, args.AdvanceNext)
			case "todo":
				_, _, err = s.SetStatus(prof, proj, args.IDs, store.StatusTodo, false)
			case "rename":
				if len(args.IDs) == 0 {
					return fmt.Errorf("rename requires ids[0]")
				}
				_, err = s.RenameTodo(prof, proj, args.IDs[0], args.Title)
			case "rm":
				_, err = s.RemoveTodos(prof, proj, args.IDs)
			case "clear_done":
				_, err = s.ClearTodos(prof, proj, true)
			default:
				return fmt.Errorf("unsupported action %q", args.Action)
			}
			return err
		})
		if err != nil {
			return "", err
		}
		return updated.FormatOneLine(prof, proj), nil

	case "jt_open":
		var args struct {
			Direction string `json:"direction"`
			Ratio     int    `json:"ratio"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		res, err := rex.OpenPane(rex.OpenOptions{
			Direction: args.Direction,
			Ratio:     args.Ratio,
		})
		if err != nil {
			return "", err
		}
		return res.Message, nil

	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}
