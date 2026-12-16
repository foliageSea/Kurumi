package mcpserver

import (
	"context"
	"encoding/json"
	"kurumi/internal/agentctrl"
	"strings"
	"testing"
)

func TestP1Screen(t *testing.T) {
	s := New("test", &mockBackend{})
	for _, tool := range []string{"desktop_inspect", "screen_capture"} {
		for _, args := range []string{`{"quality":200}`, `{"max_width":0}`, `{"quality":0}`, `{"format":"gif"}`, `{"region":{"width":1,"height":1}}`} {
			if !s.executeTool(context.Background(), tool, json.RawMessage(args)).IsError {
				t.Fatal(tool, args)
			}
		}
	}
	r := s.screenResult(context.Background(), agentctrl.ScreenCaptureResult{Requested: &agentctrl.CaptureRegion{Width: 100}, Actual: &agentctrl.CaptureRegion{Width: 50}}, false)
	if !strings.Contains(r.Content[1].Text, `"clipped":true`) {
		t.Fatal(r)
	}
}

func TestP1BrowserTitle(t *testing.T) {
	b := &desktopMock{wins: []agentctrl.WindowInfo{{HWND: 5, PID: 4, Focused: true, ClassName: "Chrome_WidgetWin_1", Exe: "chrome.exe", Title: "Example Domain"}, {HWND: 6, Title: "Wrong"}}}
	b.allowLaunch = true
	s := New("test", b)
	call := func(raw string) callToolResult {
		return s.executeTool(context.Background(), "browser_open", json.RawMessage(raw))
	}
	r := call(`{"wait_title":"example"}`)
	var v map[string]any
	if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &v) != nil || v["title_matched"] != true || v["page_verified"] != false {
		t.Fatal(r)
	}
	if r = call(`{"wait_title":"Wrong","timeout_ms":10}`); !r.IsError || !strings.Contains(r.Content[0].Text, "TIMEOUT") {
		t.Fatal(r)
	}
}

type visibilityMock struct {
	desktopMock
	changed bool
}

func (b *visibilityMock) SetSessionVisibility(_ context.Context, visible bool) error {
	b.wins[0].Focused = false
	b.wins[1].Focused = visible && b.changed
	return nil
}
func (b *visibilityMock) CallAgent(ctx context.Context, method string, p, out any) error {
	if method == agentctrl.MethodWindowFocus {
		b.wins[0].Focused = true
	}
	return b.desktopMock.CallAgent(ctx, method, p, out)
}
func TestP1Visibility(t *testing.T) {
	for _, changed := range []bool{true, false} {
		b := &visibilityMock{changed: changed}
		b.wins = []agentctrl.WindowInfo{{PID: 1, HWND: 10, Focused: true}, {PID: 2, HWND: 11}}
		s := New("test", b)
		s.setVisibility(context.Background(), false)
		r := s.setVisibility(context.Background(), true)
		if r.IsError || b.wins[0].Focused == changed || b.wins[1].Focused != changed {
			t.Fatal(r, b.wins)
		}
	}
}

func TestP1Permissions(t *testing.T) {
	b := &mockBackend{}
	s := New("test", b)
	for _, enabled := range []bool{false, true} {
		b.allowLaunch = enabled
		b.allowKill = !enabled
		s.SetPaused(enabled)
		r := s.executeTool(context.Background(), "session_status", nil)
		var st SessionStatus
		if json.Unmarshal([]byte(r.Content[0].Text), &st) != nil || st.Permissions.AppLaunch != enabled || st.Permissions.ProcessKill == enabled || st.MCPControlPaused != enabled {
			t.Fatal(r)
		}
	}
}

func TestP1WindowFilters(t *testing.T) {
	b := &desktopMock{wins: []agentctrl.WindowInfo{{HWND: 1, Exe: "explorer.exe", ClassName: "CabinetWClass"}, {HWND: 2, ClassName: "Progman"}, {HWND: 3, Exe: "TextInputHost.exe"}, {HWND: 4, OwnerHWND: 1}, {HWND: 5, Popup: true}}}
	s := New("test", b)
	for raw, n := range map[string]int{`{}`: 5, `{"main_only":true}`: 1, `{"include_system":false}`: 3, `{"include_system":true}`: 5} {
		r := s.executeTool(context.Background(), "window_list", json.RawMessage(raw))
		var out agentctrl.WindowListResult
		if json.Unmarshal([]byte(r.Content[0].Text), &out) != nil || len(out.Windows) != n || out.Windows[0].HWND != 1 {
			t.Fatal(raw, r)
		}
	}
}

func TestP1FailureContract(t *testing.T) {
	s := New("test", &mockBackend{})
	for _, tc := range []struct {
		tool, raw, code string
		retry           bool
	}{
		{"process_kill", `{}`, "PERMISSION_DENIED", false}, {"window_wait", `{"pid":123,"timeout_ms":5}`, "TIMEOUT", true}, {"screen_capture", `{"quality":101}`, "INVALID_ARGUMENT", false},
	} {
		r := s.executeTool(context.Background(), tc.tool, json.RawMessage(tc.raw))
		e := r.StructuredContent
		if !r.IsError || e == nil || e.Code != tc.code || e.Message != r.Content[0].Text || e.Retryable != tc.retry {
			t.Fatal(tc, r, e)
		}
		raw, _ := json.Marshal(r)
		if !strings.Contains(string(raw), `"structuredContent"`) {
			t.Fatal(string(raw))
		}
	}
	for _, msg := range []string{"TIMEOUT: url_submitted=true", "已完成 2 字符: FOCUS_CHANGED: 预期窗口", "context deadline exceeded"} {
		if e := classifyFailure("keyboard_type", msg); e.Retryable || e.Code == "TOOL_ERROR" {
			t.Fatal(e)
		}
	}
}
