package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kurumi/internal/agentctrl"
)

type mockBackend struct {
	allowKill   bool
	allowLaunch bool
	lastMethod  string
	logs        []string
}

func (m *mockBackend) SessionStatus(ctx context.Context) (SessionStatus, error) {
	return SessionStatus{
		Running:            true,
		State:              "已连接运行中",
		Visible:            true,
		ChildSessionID:     2,
		DesktopWidth:       1280,
		DesktopHeight:      720,
		ScalePct:           100,
		InputAgentOnline:   true,
		ControlAgentOnline: true,
	}, nil
}

func (m *mockBackend) StartSession(ctx context.Context) error                { return nil }
func (m *mockBackend) StopSession(ctx context.Context, logoff bool) error    { return nil }
func (m *mockBackend) SetSessionVisibility(ctx context.Context, v bool) error { return nil }
func (m *mockBackend) ListProcesses(ctx context.Context, query string) ([]ProcessEntry, error) {
	return []ProcessEntry{{PID: 1001, Name: "demo.exe", MemoryHuman: "42 MB", Threads: 4}}, nil
}
func (m *mockBackend) KillProcess(ctx context.Context, pid uint32, tree bool) error { return nil }
func (m *mockBackend) CallAgent(ctx context.Context, method string, params any, out any) error {
	m.lastMethod = method
	if method == agentctrl.MethodScreenCapture {
		if res, ok := out.(*agentctrl.ScreenCaptureResult); ok {
			*res = agentctrl.ScreenCaptureResult{
				Width:        640,
				Height:       360,
				ScreenWidth:  1280,
				ScreenHeight: 720,
				Format:       "jpeg",
				MimeType:     "image/jpeg",
				DataBase64:   "ZmFrZWltYWdl",
			}
		}
	}
	return nil
}
func (m *mockBackend) AllowProcessKill() bool            { return m.allowKill }
func (m *mockBackend) AllowAppLaunch() bool              { return m.allowLaunch }
func (m *mockBackend) OnToolLog(level, msg string)       { m.logs = append(m.logs, level+":"+msg) }
func (m *mockBackend) OnActivityChange(ActivitySnapshot) {}

func postMCP(t *testing.T, handler http.Handler, token, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestMCPInitializeListCallAuthAndPause(t *testing.T) {
	mb := &mockBackend{}
	srv := New("0.1.0", mb)
	srv.SetAuthToken("secret-123")
	h := srv.Handler()

	// 1. Unauthorized rejected.
	unauth := postMCP(t, h, "wrong", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}

	// 2. Initialize returns protocolVersion + Mcp-Session-Id.
	initRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if initRec.Code != http.StatusOK {
		t.Fatalf("initialize status=%d body=%s", initRec.Code, initRec.Body.String())
	}
	if initRec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatalf("expected Mcp-Session-Id header")
	}

	var initResp struct{ Result initializeResult }
	if err := json.Unmarshal(initRec.Body.Bytes(), &initResp); err != nil {
		t.Fatal(err)
	}
	for _, hint := range []string{"session_status", "复用", "control_agent_online", "window_list", "session_stop"} {
		if !strings.Contains(initResp.Result.Instructions, hint) {
			t.Errorf("initialize instructions missing %q", hint)
		}
	}

	// 3. tools/list contains screen_capture and mouse_click.
	listRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "screen_capture") || !strings.Contains(listRec.Body.String(), "mouse_click") {
		t.Fatalf("unexpected tools/list: %s", listRec.Body.String())
	}

	// 4. screen_capture returns image content + metadata text.
	capRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"screen_capture","arguments":{"max_width":640}}}`)
	if capRec.Code != http.StatusOK {
		t.Fatalf("screen_capture status=%d", capRec.Code)
	}
	var capResp struct {
		Result callToolResult `json:"result"`
	}
	if err := json.Unmarshal(capRec.Body.Bytes(), &capResp); err != nil {
		t.Fatalf("decode capture resp: %v", err)
	}
	if capResp.Result.IsError || len(capResp.Result.Content) != 2 || capResp.Result.Content[0].Type != "image" || capResp.Result.Content[0].Data != "ZmFrZWltYWdl" {
		t.Fatalf("unexpected capture content: %+v", capResp.Result)
	}

	// 5. Permission gate blocks process_kill when disabled.
	killRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"process_kill","arguments":{"pid":1001}}}`)
	var killResp struct {
		Result callToolResult `json:"result"`
	}
	_ = json.Unmarshal(killRec.Body.Bytes(), &killResp)
	if !killResp.Result.IsError {
		t.Fatalf("expected process_kill to be blocked when AllowProcessKill=false")
	}

	// 6. Pause gate blocks mutating tools but still allows read-only session_status.
	srv.SetPaused(true)
	clickRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"mouse_click","arguments":{"x":10,"y":20}}}`)
	var clickResp struct {
		Result callToolResult `json:"result"`
	}
	_ = json.Unmarshal(clickRec.Body.Bytes(), &clickResp)
	if !clickResp.Result.IsError {
		t.Fatalf("expected mouse_click to be blocked while paused")
	}

	statRec := postMCP(t, h, "secret-123", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"session_status"}}`)
	var statResp struct {
		Result callToolResult `json:"result"`
	}
	_ = json.Unmarshal(statRec.Body.Bytes(), &statResp)
	if statResp.Result.IsError || !strings.Contains(statResp.Result.Content[0].Text, `"mcp_control_paused": true`) {
		t.Fatalf("expected session_status to succeed while paused: %+v", statResp.Result)
	}
}

func TestStdioBridgeEndToEnd(t *testing.T) {
	mb := &mockBackend{}
	srv := New("0.1.0", mb)
	srv.SetAuthToken("tok-bridge")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mouse_click","arguments":{"x":100,"y":200}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := RunStdioBridge(ts.URL+"/mcp", "tok-bridge", strings.NewReader(input), &out); err != nil {
		t.Fatalf("RunStdioBridge failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 response lines (notification skipped), got %d: %q", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("unexpected initialize reply: %s", lines[0])
	}
	if !strings.Contains(lines[1], `\"x\": 100`) || mb.lastMethod != agentctrl.MethodMouseClick {
		t.Fatalf("unexpected mouse_click reply: %s (lastMethod=%s)", lines[1], mb.lastMethod)
	}
}
