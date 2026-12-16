package mcpserver

import (
	"context"
	"encoding/json"
	"time"
)

const (
	ProtocolVersionLatest = "2025-03-26"
	ProtocolVersionCompat = "2024-11-05"
)

// --- JSON-RPC 2.0 ---

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (r rpcRequest) isNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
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

const (
	errCodeParse          = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
	errCodeInternal       = -32603
	errCodeServer         = -32000
)

// --- MCP protocol structs ---

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

type initializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    serverCapabilities `json:"capabilities"`
	ServerInfo      serverInfo         `json:"serverInfo"`
	Instructions    string             `json:"instructions,omitempty"`
}

type serverCapabilities struct {
	Tools map[string]any `json:"tools"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type listToolsResult struct {
	Tools []toolDefinition `json:"tools"`
}

type callToolParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type contentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type callToolResult struct {
	StructuredContent *toolFailure  `json:"structuredContent,omitempty"`
	Content           []contentItem `json:"content"`
	IsError           bool          `json:"isError,omitempty"`
}

// --- Backend bridge interface implemented by internal/app ---

type SessionPermissions struct {
	AppLaunch   bool `json:"app_launch"`
	ProcessKill bool `json:"process_kill"`
}

// SessionStatus summarizes the live child session state for AI agents.
type SessionStatus struct {
	Permissions        SessionPermissions `json:"permissions"`
	Running            bool               `json:"running"`
	State              string             `json:"state"`
	Visible            bool               `json:"visible"`
	ChildSessionID     uint32             `json:"child_session_id"`
	DesktopWidth       int                `json:"desktop_width"`
	DesktopHeight      int                `json:"desktop_height"`
	ScalePct           int                `json:"scale_pct"`
	InputAgentOnline   bool               `json:"input_agent_online"`
	ControlAgentOnline bool               `json:"control_agent_online"`
	MCPControlPaused   bool               `json:"mcp_control_paused"`
}

// ProcessEntry describes one process running in the child session.
type ProcessEntry struct {
	PID         uint32 `json:"pid"`
	Name        string `json:"name"`
	MemoryBytes uint64 `json:"memory_bytes"`
	MemoryHuman string `json:"memory_human"`
	Threads     uint32 `json:"threads"`
	ExePath     string `json:"exe_path,omitempty"`
}

// ActivitySnapshot tracks live MCP server status for the Kurumi UI.
type ActivitySnapshot struct {
	Running    bool
	ListenAddr string
	Paused     bool
	ActiveTool string
	TotalCalls uint64
	LastTool   string
	LastCallAt time.Time
	LastError  string
}

// Backend decouples MCP tool execution from the GUI App implementation.
type Backend interface {
	SessionStatus(ctx context.Context) (SessionStatus, error)
	StartSession(ctx context.Context) error
	StopSession(ctx context.Context, logoff bool) error
	SetSessionVisibility(ctx context.Context, visible bool) error
	ListProcesses(ctx context.Context, query string) ([]ProcessEntry, error)
	KillProcess(ctx context.Context, pid uint32, tree bool) error
	CallAgent(ctx context.Context, method string, params any, out any) error
	AllowProcessKill() bool
	AllowAppLaunch() bool
	OnToolLog(level, msg string)
	OnActivityChange(snap ActivitySnapshot)
}
