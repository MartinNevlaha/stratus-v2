// Package mcp implements the Model Context Protocol over stdio.
// Spec: https://modelcontextprotocol.io/specification
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"sync"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

// protocolVersions are the MCP revisions this server speaks, newest first. A client is
// answered with the revision it asked for when it is one of these, else the newest.
// 2025-03-26 is left out: it requires JSON-RPC batches, which this server does not handle.
var protocolVersions = []string{"2025-06-18", "2024-11-05"}

// Server handles MCP JSON-RPC communication over stdio.
type Server struct {
	// instructionsFn builds the instructions of the initialize reply; nil gives the
	// default ones.
	instructionsFn func() string
	tools          map[string]Tool
	reader         *bufio.Reader
	writer         io.Writer
	// mu guards held and writes to writer, so that each response is one whole line.
	mu      sync.Mutex
	held    map[string]context.CancelFunc // the blocking calls that run, by raw request id
	running sync.WaitGroup                // their goroutines
}

// Tool represents a callable MCP tool.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	// ReadOnly marks a tool that only reads Stratus state (annotated readOnlyHint).
	ReadOnly bool
	// Meta is listed as the tool's _meta when set; Claude Code reads
	// "anthropic/requiresUserInteraction" from it to ask the user before the call.
	Meta    map[string]any
	Handler func(args map[string]any) (any, error)
	// Blocking takes the place of Handler for a tool that waits. It runs beside the other
	// calls, and ctx ends it when the client cancels the call or closes the input.
	Blocking func(ctx context.Context, args map[string]any) (any, error)
}

// New creates a new MCP server reading from stdin and writing to stdout.
func New() *Server {
	return &Server{
		tools:  make(map[string]Tool),
		reader: bufio.NewReader(os.Stdin),
		writer: os.Stdout,
	}
}

// SetInstructions sets how the initialize reply gets its instructions; fn is called once
// per initialize.
func (s *Server) SetInstructions(fn func() string) {
	s.instructionsFn = fn
}

// instructionsText is the instructions of the initialize reply. Without SetInstructions
// they are the ones of a session with no role and the default roles table.
func (s *Server) instructionsText() string {
	if s.instructionsFn != nil {
		return s.instructionsFn()
	}
	return Instructions("", roles.Default())
}

// Register adds a tool to the server.
func (s *Server) Register(t Tool) {
	s.tools[t.Name] = t
}

// Serve runs the MCP request/response loop until EOF. Requests are answered in order, except
// the calls of blocking tools: those are answered when they end.
func (s *Server) Serve() error {
	// At the end of input nobody is left to read the answer of a blocking call: end them all.
	ctx, cancel := context.WithCancel(context.Background())
	defer s.running.Wait()
	defer cancel()
	for {
		line, err := s.reader.ReadString('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}

		s.handleLine(ctx, []byte(line))
	}
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	// ID stays raw to tell a notification (no id) from a request with a null id.
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type jsonRPCResponse struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      any           `json:"id,omitempty"`
	Result  any           `json:"result,omitempty"`
	Error   *jsonRPCError `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// handleLine handles one JSON-RPC message read from stdin.
func (s *Server) handleLine(ctx context.Context, line []byte) {
	var req jsonRPCRequest
	if err := json.Unmarshal(line, &req); err != nil {
		s.sendError(nil, -32700, "parse error")
		return
	}
	if string(req.ID) == "null" {
		s.sendError(nil, -32600, "invalid request: id must not be null")
		return
	}
	s.handle(ctx, req)
}

func (s *Server) handle(ctx context.Context, req jsonRPCRequest) {
	// A message without an id is a notification: it never gets a response.
	if len(req.ID) == 0 {
		if req.Method == "notifications/cancelled" {
			s.cancelCall(req.Params)
		}
		return
	}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := protocolVersions[0]
		if slices.Contains(protocolVersions, params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		s.send(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "stratus", "version": "2.0.0"},
			"instructions":    s.instructionsText(),
		})

	case "ping":
		s.send(req.ID, map[string]any{})

	case "tools/list":
		// Sorted, so every session sees the same tool list.
		list := make([]map[string]any, 0, len(s.tools))
		for _, t := range s.tools {
			entry := map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			}
			if t.ReadOnly {
				entry["annotations"] = map[string]any{"readOnlyHint": true}
			}
			if t.Meta != nil {
				entry["_meta"] = t.Meta
			}
			list = append(list, entry)
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["name"].(string) < list[j]["name"].(string) })
		s.send(req.ID, map[string]any{"tools": list})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			s.sendError(req.ID, -32602, "invalid params")
			return
		}
		tool, ok := s.tools[params.Name]
		if !ok {
			s.sendError(req.ID, -32601, fmt.Sprintf("tool %q not found", params.Name))
			return
		}
		if tool.Blocking != nil {
			s.startCall(ctx, req.ID, func(ctx context.Context) (any, error) { return tool.Blocking(ctx, params.Arguments) })
			return
		}
		s.send(req.ID, toolResult(tool.Handler(params.Arguments)))

	default:
		s.sendError(req.ID, -32601, fmt.Sprintf("method %q not found", req.Method))
	}
}

// toolResult is the result of a tools/call from what the tool returned.
func toolResult(result any, err error) map[string]any {
	if err != nil {
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": "error: " + err.Error()}},
			"isError": true,
		}
	}
	// A string result is the text itself; anything else is sent as JSON.
	text, ok := result.(string)
	if !ok {
		raw, _ := json.Marshal(result)
		text = string(raw)
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

// startCall runs a blocking call in its own goroutine and answers it when it ends, unless it
// was cancelled.
func (s *Server) startCall(ctx context.Context, id json.RawMessage, call func(context.Context) (any, error)) {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string]context.CancelFunc{}
	}
	s.held[string(id)] = cancel
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		defer cancel()
		result := toolResult(call(ctx))
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.held, string(id))
		// Looked at under the lock that a cancel takes: a cancelled call is never answered.
		if ctx.Err() == nil {
			s.write(jsonRPCResponse{JSONRPC: "2.0", ID: id, Result: result})
		}
	}()
}

// cancelCall ends the blocking call that a notifications/cancelled names, if it still runs.
func (s *Server) cancelCall(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel, ok := s.held[string(p.RequestID)]; ok {
		cancel()
	}
}

func (s *Server) send(id any, result any) {
	resp := jsonRPCResponse{JSONRPC: "2.0", ID: id, Result: result}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(resp)
}

func (s *Server) sendError(id any, code int, msg string) {
	resp := jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &jsonRPCError{Code: code, Message: msg},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(resp)
}

// write writes one response line; the caller holds mu.
func (s *Server) write(resp jsonRPCResponse) {
	data, _ := json.Marshal(resp)
	_, _ = fmt.Fprintf(s.writer, "%s\n", data)
}
