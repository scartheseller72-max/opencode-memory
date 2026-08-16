// Package mcp implements a Model Context Protocol (MCP) server over stdio
// exposing the persistent memory store as tools. This lets the opencode agent
// (bundled in the OpenCode Desktop sidecar) store and recall memories across
// sessions — add the binary as an MCP server in opencode's config.json.
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"opencode-memory/internal/store"
)

const (
	ProtocolVersion = "2024-11-05"
	ServerName      = "opencode-memory"
	ServerVersion   = "1.0.0"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Result  any    `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Server is the MCP stdio server.
type Server struct {
	db *store.Store
	// Log writes diagnostics to stderr (never stdout — stdout is the protocol).
	Log *log.Logger
}

// New creates the MCP server bound to the given store.
func New(db *store.Store) *Server {
	return &Server{db: db, Log: log.New(os.Stderr, "[mcp] ", log.LstdFlags)}
}

// Run serves MCP over stdin/stdout until EOF.
func (s *Server) Run(in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			s.Log.Printf("invalid message: %v", err)
			continue
		}
		if msg.Method == "notifications/initialized" || msg.Method == "notifications/cancelled" {
			continue
		}
		var resp rpcResponse
		resp.JSONRPC = "2.0"
		resp.ID = nil
		if msg.ID != nil {
			var id any
			if err := json.Unmarshal(*msg.ID, &id); err == nil {
				resp.ID = id
			}
		}
		switch msg.Method {
		case "initialize":
			resp.Result = map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
				"serverInfo":      map[string]any{"name": ServerName, "version": ServerVersion},
			}
		case "ping":
			resp.Result = map[string]any{}
		case "tools/list":
			resp.Result = map[string]any{"tools": s.tools()}
		case "tools/call":
			call, err := s.callTool(msg.Params)
			if err != nil {
				resp.Error = &rpcError{Code: -32603, Message: err.Error()}
			} else {
				resp.Result = call
			}
		default:
			resp.Error = &rpcError{Code: -32601, Message: "method not found: " + msg.Method}
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) tools() []tool {
	return []tool{
		{
			Name:        "memory_store",
			Description: "Persist a memory (fact, decision, snippet, task note) so it survives across sessions. Always store durable facts here: user preferences, project decisions, gotchas, API details.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content":    map[string]any{"type": "string", "description": "The memory content. Be concrete and self-contained."},
					"kind":       map[string]any{"type": "string", "description": "note | fact | decision | snippet | task", "enum": []string{"note", "fact", "decision", "snippet", "task"}},
					"project":    map[string]any{"type": "string", "description": "Project/directory this memory belongs to (optional)."},
					"session":    map[string]any{"type": "string", "description": "Session id this memory came from (optional)."},
					"title":      map[string]any{"type": "string", "description": "Short title (optional)."},
					"importance": map[string]any{"type": "integer", "description": "0-5, how important this memory is. Default 2.", "minimum": 0, "maximum": 5},
					"metadata":   map[string]any{"type": "object", "description": "Optional structured metadata."},
				},
				"required": []string{"content"},
			},
		},
		{
			Name:        "memory_recall",
			Description: "Retrieve memories relevant to a question or task, ranked by relevance, importance and recency. Use at the start of a session or when context is missing.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":           map[string]any{"type": "string", "description": "What to look for (full-text). Empty returns the most recallable memories."},
					"project":         map[string]any{"type": "string", "description": "Restrict to one project (optional)."},
					"limit":           map[string]any{"type": "integer", "description": "Max results. Default 10, max 50."},
					"min_importance":  map[string]any{"type": "integer", "description": "Only memories with importance >= this (optional)."},
				},
			},
		},
		{
			Name:        "memory_search",
			Description: "Exact full-text search over memories, newest first. Use when recall ranking is not wanted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q":       map[string]any{"type": "string", "description": "Search terms."},
					"project": map[string]any{"type": "string"},
					"kind":    map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "description": "Default 20, max 100."},
				},
				"required": []string{"q"},
			},
		},
		{
			Name:        "memory_list",
			Description: "List recent memories, optionally filtered by project/kind.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{"type": "string"},
					"kind":    map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "description": "Default 20, max 100."},
					"offset":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "memory_update",
			Description: "Update an existing memory (title, content, importance, project...).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":         map[string]any{"type": "string", "description": "Memory id."},
					"title":      map[string]any{"type": "string"},
					"content":    map[string]any{"type": "string"},
					"importance": map[string]any{"type": "integer", "minimum": 0, "maximum": 5},
					"kind":       map[string]any{"type": "string"},
					"project":    map[string]any{"type": "string"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "memory_delete",
			Description: "Delete a memory by id.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{"id": map[string]any{"type": "string"}},
				"required": []string{"id"},
			},
		},
		{
			Name:        "memory_stats",
			Description: "Store statistics: count by kind, projects, kv entries, db size.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "memory_prune",
			Description: "Delete low-importance memories older than a cutoff (default: importance < 2 and older than 90 days).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"older_than_days": map[string]any{"type": "integer", "description": "Default 90."},
					"min_importance":  map[string]any{"type": "integer", "description": "Memories below this importance are candidates. Default 2."},
				},
			},
		},
	}
}

func (s *Server) callTool(params json.RawMessage) (toolResult, error) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return toolResult{}, fmt.Errorf("bad call params: %w", err)
	}
	args := p.Arguments
	if args == nil {
		args = map[string]any{}
	}
	// text converts an argument to a string; absent values become "".
	text := func(v any) string {
		if v == nil {
			return ""
		}
		switch t := v.(type) {
		case string:
			return t
		case json.Number:
			return t.String()
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		default:
			return fmt.Sprintf("%v", v)
		}
	}
	switch p.Name {
	case "memory_store":
		imp := intFrom(args["importance"], 2)
		meta, _ := json.Marshal(args["metadata"])
		var md map[string]any
		_ = json.Unmarshal(meta, &md)
		m, err := s.db.Create(store.NewMemory{
			Kind:       text(args["kind"]),
			Project:    text(args["project"]),
			Session:    text(args["session"]),
			Title:      text(args["title"]),
			Content:    text(args["content"]),
			Importance: imp,
			Metadata:   md,
		})
		if err != nil {
			return toolResult{}, err
		}
		b, _ := json.Marshal(m)
		return toolResult{Content: []toolContent{{Type: "text", Text: string(b)}}}, nil
	case "memory_recall":
		limit := intFrom(args["limit"], 10)
		minImp := intFrom(args["min_importance"], 0)
		mems, err := s.db.Recall(text(args["query"]), text(args["project"]), limit, minImp)
		if err != nil {
			return toolResult{}, err
		}
		return toolResult{Content: []toolContent{{Type: "text", Text: memoriesJSON(mems)}}}, nil
	case "memory_search":
		limit := intFrom(args["limit"], 20)
		mems, err := s.db.List(store.ListOptions{
			Project: text(args["project"]),
			Kind:    text(args["kind"]),
			Query:   text(args["q"]),
			Limit:   limit,
		})
		if err != nil {
			return toolResult{}, err
		}
		return toolResult{Content: []toolContent{{Type: "text", Text: memoriesJSON(mems)}}}, nil
	case "memory_list":
		limit := intFrom(args["limit"], 20)
		offset := intFrom(args["offset"], 0)
		mems, err := s.db.List(store.ListOptions{
			Project: text(args["project"]),
			Kind:    text(args["kind"]),
			Limit:   limit,
			Offset:  offset,
		})
		if err != nil {
			return toolResult{}, err
		}
		return toolResult{Content: []toolContent{{Type: "text", Text: memoriesJSON(mems)}}}, nil
	case "memory_update":
		id := text(args["id"])
		u := store.UpdateMemory{}
		if v, ok := args["title"]; ok {
			t := text(v)
			u.Title = &t
		}
		if v, ok := args["content"]; ok {
			c := text(v)
			u.Content = &c
		}
		if v, ok := args["importance"]; ok {
			i := intFrom(v, 0)
			u.Importance = &i
		}
		if v, ok := args["kind"]; ok {
			k := text(v)
			u.Kind = &k
		}
		if v, ok := args["project"]; ok {
			p := text(v)
			u.Project = &p
		}
		m, err := s.db.Update(id, u)
		if err != nil {
			return toolResult{}, err
		}
		b, _ := json.Marshal(m)
		return toolResult{Content: []toolContent{{Type: "text", Text: string(b)}}}, nil
	case "memory_delete":
		if err := s.db.Delete(text(args["id"])); err != nil {
			return toolResult{}, err
		}
		return toolResult{Content: []toolContent{{Type: "text", Text: "deleted"}}}, nil
	case "memory_stats":
		st, err := s.db.Stats()
		if err != nil {
			return toolResult{}, err
		}
		b, _ := json.Marshal(st)
		return toolResult{Content: []toolContent{{Type: "text", Text: string(b)}}}, nil
	case "memory_prune":
		days := intFrom(args["older_than_days"], 90)
		minImp := intFrom(args["min_importance"], 2)
		cutoff := time.Now().AddDate(0, 0, -days)
		n, err := s.db.Prune(cutoff, minImp)
		if err != nil {
			return toolResult{}, err
		}
		return toolResult{Content: []toolContent{{Type: "text", Text: fmt.Sprintf(`{"deleted":%d}`, n)}}}, nil
	default:
		return toolResult{}, fmt.Errorf("unknown tool: %s", p.Name)
	}
}

func memoriesJSON(mems []store.Memory) string {
	b, err := json.Marshal(mems)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func intFrom(v any, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case json.Number:
		i, _ := t.Int64()
		return int(i)
	case string:
		var i int
		if _, err := fmt.Sscanf(t, "%d", &i); err == nil {
			return i
		}
	}
	return def
}