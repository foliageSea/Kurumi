package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Server exposes Kurumi child-session controls as a local Streamable HTTP MCP server.
type Server struct {
	history      []Operation          // protected by mu, ordered by call start
	pending      map[uint64]Operation // active calls can outlive the rolling history
	observer     func(Operation)
	sessionEpoch uint64
	desktopMu    sync.Mutex
	hiddenFocus  focusSnapshot // protected by desktopMu
	version      string
	backend      Backend

	mu         sync.RWMutex
	httpSrv    *http.Server
	listener   net.Listener
	listenAddr string
	authToken  string
	running    bool
	paused     bool
	activeTool string
	totalCalls uint64
	lastTool   string
	lastCallAt time.Time
	lastErr    string
}

// New creates a stopped MCP Server bound to the given Kurumi backend.
func New(appVersion string, backend Backend) *Server {
	if strings.TrimSpace(appVersion) == "" {
		appVersion = "dev"
	}
	return &Server{
		version: appVersion,
		backend: backend,
	}
}

// Start binds to 127.0.0.1:<port> and starts serving MCP requests.
// If already running, it cleanly restarts on the requested port and token.
func (s *Server) Start(port int, authToken string) error {
	if err := s.Stop(); err != nil {
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.mu.Lock()
		s.lastErr = err.Error()
		s.mu.Unlock()
		s.notifyActivity()
		return fmt.Errorf("监听 MCP 端口 %s 失败: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handleMCP)
	mux.HandleFunc("/health", s.handleHealth)

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.mu.Lock()
	s.listener = ln
	s.httpSrv = srv
	s.listenAddr = ln.Addr().String()
	s.authToken = strings.TrimSpace(authToken)
	s.running = true
	s.lastErr = ""
	s.mu.Unlock()

	s.notifyActivity()

	go func() {
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.mu.Lock()
			if s.httpSrv == srv {
				s.running = false
				s.lastErr = err.Error()
			}
			s.mu.Unlock()
			s.notifyActivity()
		}
	}()
	return nil
}

// Stop shuts down the local HTTP listener cleanly.
func (s *Server) Stop() error {
	s.mu.Lock()
	srv := s.httpSrv
	s.httpSrv = nil
	s.listener = nil
	wasRunning := s.running
	s.running = false
	s.activeTool = ""
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	if wasRunning {
		s.notifyActivity()
	}
	return nil
}

// SetAuthToken updates the Bearer token without restarting the listener.
func (s *Server) SetAuthToken(token string) {
	s.mu.Lock()
	s.authToken = strings.TrimSpace(token)
	s.mu.Unlock()
}

// SetPaused enables or disables the AI control emergency-stop pause gate.
func (s *Server) SetPaused(paused bool) {
	s.mu.Lock()
	changed := s.paused != paused
	s.paused = paused
	s.mu.Unlock()
	if changed {
		s.notifyActivity()
	}
}

// IsPaused reports whether AI mutating tool calls are currently paused.
func (s *Server) IsPaused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

// Activity returns a snapshot of current MCP server state for UI rendering.
func (s *Server) Activity() ActivitySnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ActivitySnapshot{
		Running:    s.running,
		ListenAddr: s.listenAddr,
		Paused:     s.paused,
		ActiveTool: s.activeTool,
		TotalCalls: s.totalCalls,
		LastTool:   s.lastTool,
		LastCallAt: s.lastCallAt,
		LastError:  s.lastErr,
	}
}

// Handler returns the HTTP handler (useful for httptest in unit tests).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handleMCP)
	mux.HandleFunc("/health", s.handleHealth)
	return mux
}

func (s *Server) notifyActivity() {
	if s.backend != nil {
		s.backend.OnActivityChange(s.Activity())
	}
}

func (s *Server) checkAuth(r *http.Request) bool {
	s.mu.RLock()
	expected := s.authToken
	s.mu.RUnlock()
	if expected == "" {
		return true
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	act := s.Activity()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"name":        "Kurumi",
		"version":     s.version,
		"paused":      act.Paused,
		"total_calls": act.TotalCalls,
	})
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if !s.checkAuth(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: errCodeServer, Message: "Unauthorized: invalid or missing Bearer token"},
		})
		return
	}

	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed: use POST for Streamable HTTP MCP requests", http.StatusMethodNotAllowed)
		return
	case http.MethodPost:
		// proceed below
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: errCodeParse, Message: "failed to read request body"},
		})
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: errCodeInvalidRequest, Message: "empty request body"},
		})
		return
	}

	// Support JSON-RPC batch arrays as well as single objects.
	if strings.HasPrefix(trimmed, "[") {
		var reqs []rpcRequest
		if err := json.Unmarshal([]byte(trimmed), &reqs); err != nil || len(reqs) == 0 {
			writeJSON(w, http.StatusBadRequest, rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: errCodeParse, Message: "invalid JSON-RPC batch"},
			})
			return
		}
		var resps []rpcResponse
		for _, req := range reqs {
			if resp, ok := s.dispatchRPC(r.Context(), req, w); ok {
				resps = append(resps, resp)
			}
		}
		if len(resps) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, resps)
		return
	}

	var req rpcRequest
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: errCodeParse, Message: "invalid JSON-RPC payload"},
		})
		return
	}

	resp, hasResp := s.dispatchRPC(r.Context(), req, w)
	if !hasResp {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) dispatchRPC(ctx context.Context, req rpcRequest, w http.ResponseWriter) (rpcResponse, bool) {
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: errCodeInvalidRequest, Message: "jsonrpc must be 2.0"},
		}, true
	}

	switch req.Method {
	case "initialize":
		var p initializeParams
		_ = decodeArgs(req.Params, &p)
		proto := ProtocolVersionLatest
		if p.ProtocolVersion == ProtocolVersionCompat {
			proto = ProtocolVersionCompat
		}
		if w != nil {
			w.Header().Set("Mcp-Session-Id", newSessionID())
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: initializeResult{
				ProtocolVersion: proto,
				Capabilities: serverCapabilities{
					Tools: map[string]any{"listChanged": false},
				},
				ServerInfo: serverInfo{
					Name:    "Kurumi",
					Version: s.version,
				},
				Instructions: "Kurumi 控制隔离的 Windows 子会话虚拟桌面。每次任务先调用 session_status。running=true 时复用当前子会话，不要为新任务重启；仅在 running=false 时调用 session_start。通过 session_status 确认 control_agent_online=true 后再操作桌面。打开网址优先 browser_open(url)，在已有标签跳转用 browser_navigate(url)，无需先查进程。启动图形应用用 app_open，等待窗口用 window_wait，不要反复轮询。用 desktop_inspect 同时查看截图和窗口，或 window_list 仅查窗口。窗口出现不等于网页加载完成。使用 screen_capture 观察画面并用 mouse_*/keyboard_* 交互（坐标均基于 screen_width x screen_height 原始像素）。任务结束后保持会话运行，仅在用户明确要求断开或注销时调用 session_stop。",
			},
		}, true

	case "notifications/initialized", "notifications/cancelled":
		return rpcResponse{}, false

	case "ping":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, !req.isNotification()

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  listToolsResult{Tools: toolDefinitions()},
		}, !req.isNotification()

	case "tools/call":
		var p callToolParams
		if err := decodeArgs(req.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: errCodeInvalidParams, Message: "missing tool name"},
			}, !req.isNotification()
		}

		s.mu.Lock()
		s.activeTool = p.Name
		s.totalCalls++
		s.lastTool = p.Name
		s.lastCallAt = time.Now()
		id := s.totalCalls
		s.beginOperation(id, p)
		s.mu.Unlock()
		s.notifyActivity()

		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		start := time.Now()
		res := s.executeTool(callCtx, p.Name, p.Arguments)
		cancel()

		s.mu.Lock()
		s.finishOperation(id, res)
		if s.activeTool == p.Name {
			s.activeTool = ""
		}
		s.mu.Unlock()
		s.notifyActivity()

		if s.backend != nil {
			elapsed := time.Since(start).Round(time.Millisecond)
			if res.IsError {
				msg := ""
				if len(res.Content) > 0 {
					msg = res.Content[0].Text
				}
				s.backend.OnToolLog("WARN", fmt.Sprintf("MCP [%s] 失败 (%s): %s", p.Name, elapsed, msg))
			} else {
				s.backend.OnToolLog("INFO", fmt.Sprintf("MCP [%s] 完成 (%s)", p.Name, elapsed))
			}
		}

		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}, !req.isNotification()

	default:
		if req.isNotification() {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: errCodeMethodNotFound, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}, true
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// GenerateToken produces a cryptographically random URL-safe hex token for Bearer auth.
func GenerateToken() string {
	var b [20]byte
	_, _ = rand.Read(b[:])
	return "ss_" + hex.EncodeToString(b[:])
}
