// Package mcpserver is a minimal, dependency-free implementation of the
// Model Context Protocol over the Streamable HTTP transport: JSON-RPC 2.0
// messages POSTed to a single endpoint, with a JSON response per request.
// It implements just enough of the protocol for a tools-only server —
// initialize, tools/list, tools/call — which is all an MCP host needs to
// call into this server.
//
// This server does not stream (no server-initiated SSE), so it always
// answers a POST with a single application/json body and rejects the GET
// stream with 405, as the spec permits.
package mcpserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// protocolVersion we advertise when a client doesn't specify one.
const defaultProtocolVersion = "2024-11-05"

// Tool is a single callable exposed over tools/list and tools/call.
type Tool struct {
	Name        string
	Description string
	// InputSchema is a JSON Schema object describing the tool's arguments.
	InputSchema map[string]any
	// Handler runs the tool. The returned string becomes the text content
	// of the result; a returned error is reported to the client as a
	// tool-level error (isError: true) rather than a transport failure.
	Handler func(args map[string]any) (string, error)
}

// Server dispatches JSON-RPC requests to registered tools.
type Server struct {
	Name    string
	Version string
	// Verbose logs every JSON-RPC method (not just tool calls) to stderr.
	Verbose bool
	tools   map[string]Tool
	order   []string // registration order, for stable tools/list output
}

// New creates an empty server.
func New(name, version string) *Server {
	return &Server{Name: name, Version: version, tools: map[string]Tool{}}
}

// Register adds a tool. Later registrations overwrite same-named tools.
func (s *Server) Register(t Tool) {
	if _, exists := s.tools[t.Name]; !exists {
		s.order = append(s.order, t.Name)
	}
	s.tools[t.Name] = t
}

// --- JSON-RPC wire types ---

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
	Data    any    `json:"data,omitempty"`
}

const (
	codeParseError    = -32700
	codeMethodNotFnd  = -32601
	codeInvalidParams = -32602
)

// maxBody caps an incoming request body (memory writes are small; reads
// happen device-side, so requests stay tiny).
const maxBody = 4 << 20 // 4 MiB

// ListenAndServe starts the Streamable HTTP transport, serving the MCP
// endpoint at path (e.g. "/mcp") on addr (e.g. ":8080"). It blocks.
func (s *Server) ListenAndServe(addr, path string) error {
	mux := http.NewServeMux()
	mux.Handle(path, s)
	return http.ListenAndServe(addr, mux)
}

// ServeHTTP implements the Streamable HTTP transport on a single endpoint.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handlePOST(w, r)
	case http.MethodGet:
		// We never push server-initiated messages, so there is no stream
		// to open. The spec allows answering the GET stream with 405.
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "this server does not provide an SSE stream", http.StatusMethodNotAllowed)
	case http.MethodDelete:
		// Session teardown — nothing to clean up (sessions are stateless).
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "POST, GET, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePOST(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		http.Error(w, "empty body", http.StatusBadRequest)
		return
	}

	// A POST may carry a single JSON-RPC message or a batch (array).
	var responses []rpcResponse
	var sawInitialize bool
	if trimmed[0] == '[' {
		var batch []rpcRequest
		if err := json.Unmarshal([]byte(trimmed), &batch); err != nil {
			s.writeJSON(w, http.StatusOK, "", rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: codeParseError, Message: "parse error: " + err.Error()}})
			return
		}
		for _, req := range batch {
			if req.Method == "initialize" {
				sawInitialize = true
			}
			if resp, ok := s.handleOne(req); ok {
				responses = append(responses, resp)
			}
		}
	} else {
		var req rpcRequest
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			s.writeJSON(w, http.StatusOK, "", rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: codeParseError, Message: "parse error: " + err.Error()}})
			return
		}
		if req.Method == "initialize" {
			sawInitialize = true
		}
		if resp, ok := s.handleOne(req); ok {
			responses = append(responses, resp)
		}
	}

	// On initialize, hand the client a session id to echo back on later
	// requests (we accept any value; sessions carry no server state).
	if sawInitialize {
		w.Header().Set("Mcp-Session-Id", newSessionID())
	}

	// All notifications / responses with nothing to answer → 202 Accepted.
	if len(responses) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if len(responses) == 1 {
		s.writeJSON(w, http.StatusOK, "", responses[0])
		return
	}
	s.writeJSON(w, http.StatusOK, "", responses)
}

// handleOne dispatches a single request. ok is false for notifications
// (no id), which receive no response.
func (s *Server) handleOne(req rpcRequest) (rpcResponse, bool) {
	if len(req.ID) == 0 {
		s.dispatch(req) // run notifications for side effects, discard result
		return rpcResponse{}, false
	}
	result, rerr := s.dispatch(req)
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}, true
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, _ string, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("failed to write response: %v", err)
	}
}

func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "session"
	}
	return hex.EncodeToString(b[:])
}

func (s *Server) dispatch(req rpcRequest) (any, *rpcError) {
	if s.Verbose {
		log.Printf("rpc <- %s", req.Method)
	}
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "notifications/initialized", "initialized":
		return nil, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.handleToolsList()
	case "tools/call":
		return s.handleToolsCall(req.Params)
	default:
		return nil, &rpcError{Code: codeMethodNotFnd, Message: "method not found: " + req.Method}
	}
}

func (s *Server) handleInitialize(params json.RawMessage) (any, *rpcError) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	_ = json.Unmarshal(params, &p) // params optional
	client := p.ClientInfo.Name
	if client == "" {
		client = "unknown client"
	} else if p.ClientInfo.Version != "" {
		client += " " + p.ClientInfo.Version
	}
	log.Printf("initialize: %s (protocol %s)", client, p.ProtocolVersion)
	version := p.ProtocolVersion
	if version == "" {
		version = defaultProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
	}, nil
}

func (s *Server) handleToolsList() (any, *rpcError) {
	list := make([]map[string]any, 0, len(s.order))
	for _, name := range s.order {
		t := s.tools[name]
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		list = append(list, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
		})
	}
	return map[string]any{"tools": list}, nil
}

func (s *Server) handleToolsCall(params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	t, ok := s.tools[p.Name]
	if !ok {
		return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool: " + p.Name}
	}
	if p.Arguments == nil {
		p.Arguments = map[string]any{}
	}
	start := time.Now()
	text, err := t.Handler(p.Arguments)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("tool %s(%s) -> error in %s: %v", p.Name, argSummary(p.Arguments), elapsed, err)
		// Tool-level error: report inside the result so the model can see it.
		return toolResult(fmt.Sprintf("error: %v", err), true), nil
	}
	log.Printf("tool %s(%s) -> ok in %s (%d bytes)", p.Name, argSummary(p.Arguments), elapsed, len(text))
	return toolResult(text, false), nil
}

// argSummary renders tool arguments as compact JSON for a one-line log,
// truncated so a large blob (e.g. a memory write) doesn't flood the log.
func argSummary(args map[string]any) string {
	b, err := json.Marshal(args)
	if err != nil {
		return "?"
	}
	const max = 120
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}

// toolResult builds the MCP tools/call result envelope.
func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}
