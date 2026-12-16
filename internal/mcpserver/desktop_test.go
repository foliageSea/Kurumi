package mcpserver

import (
	"context"
	"encoding/json"
	"kurumi/internal/agentctrl"
	"strings"
	"testing"
)

type desktopMock struct {
	mockBackend
	wins      []agentctrl.WindowInfo
	calls     []string
	loseFocus bool
}

func (m *desktopMock) CallAgent(ctx context.Context, method string, p, out any) error {
	m.calls = append(m.calls, method)
	if method == agentctrl.MethodWindowList {
		out.(*agentctrl.WindowListResult).Windows = m.wins
	}
	if method == agentctrl.MethodKeyboardKey && m.loseFocus {
		m.wins[0].Focused = false
	}
	return m.mockBackend.CallAgent(ctx, method, p, out)
}

func TestDesktopActions(t *testing.T) {
	m := &desktopMock{wins: []agentctrl.WindowInfo{{HWND: 12, PID: 76, Title: "Bilibili", Exe: "chrome.exe", ClassName: "Chrome_WidgetWin_1", Focused: true}}}
	s := New("test", m)
	call := func(name, args string) callToolResult {
		return s.executeTool(context.Background(), name, json.RawMessage(args))
	}
	for _, name := range []string{"browser_open", "browser_navigate", "app_open"} {
		if !call(name, `{"url":"https://www.bilibili.com/","path":"chrome"}`).IsError {
			t.Fatal(name)
		}
	}
	if len(m.calls) != 0 {
		t.Fatal("unauthorized agent call")
	}
	m.allowLaunch = true
	s.SetPaused(true)
	if !call("browser_open", `{}`).IsError {
		t.Fatal("pause bypass")
	}
	if r := call("desktop_inspect", `{}`); r.IsError || len(r.Content) != 2 || !strings.Contains(r.Content[1].Text, `"focused_hwnd":12`) {
		t.Fatal(r)
	}
	if call("window_wait", `{"title":"BILI","pid":76}`).IsError || !call("window_wait", `{"pid":77,"timeout_ms":5}`).IsError {
		t.Fatal("window matching")
	}
	s.SetPaused(false)
	if call("app_open", `{"path":"chrome"}`).IsError {
		t.Fatal("reuse")
	}
	if !call("browser_navigate", `{"url":"javascript:alert(1)"}`).IsError {
		t.Fatal("invalid URL")
	}
	if call("browser_open", `{"url":"https://www.bilibili.com/"}`).IsError || strings.Contains(strings.Join(m.calls, ","), "app_launch") {
		t.Fatal(m.calls)
	}
	m.calls = nil
	m.loseFocus = true
	if !call("browser_navigate", `{"url":"https://www.bilibili.com/"}`).IsError || strings.Contains(strings.Join(m.calls, ","), "keyboard_type") {
		t.Fatal("typed after loss of focus")
	}
}

func TestP0Submission(t *testing.T) {
	s := New("test", &desktopMock{})
	r := s.executeTool(context.Background(), "keyboard_type", json.RawMessage(`{"text":"您好","settle_ms":0}`))
	var data map[string]any
	if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &data) != nil || data["verified"] != false || data["status"] != "submitted" {
		t.Fatal(r)
	}
	if !s.executeTool(context.Background(), "keyboard_type", json.RawMessage(`{"text":"x","settle_ms":5001}`)).IsError {
		t.Fatal("invalid settle accepted")
	}
}

func TestP0Focus(t *testing.T) {
	b := &desktopMock{wins: []agentctrl.WindowInfo{{HWND: 42}}}
	s := New("test", b)
	for _, focused := range []bool{false, true} {
		b.wins[0].Focused = focused
		r := s.executeTool(context.Background(), "window_focus", json.RawMessage(`{"hwnd":42}`))
		if r.IsError == focused {
			t.Fatal(r)
		}
	}
}

func TestP0NotepadNames(t *testing.T) {
	b := &desktopMock{wins: []agentctrl.WindowInfo{{HWND: 42, Title: "A - Notepad", Exe: "Notepad.exe", Focused: true}}}
	b.allowLaunch = true
	s := New("test", b)
	for _, name := range []string{"notepad", "NOTEPAD", "notepad.exe", "C:/Windows/Notepad.EXE"} {
		raw, _ := json.Marshal(map[string]any{"path": name, "title": "notePAD", "timeout_ms": 10})
		if r := s.executeTool(context.Background(), "app_open", raw); r.IsError {
			t.Fatal(name, r)
		}
	}
	if strings.Contains(strings.Join(b.calls, ","), "app_launch") {
		t.Fatal(b.calls)
	}
	if !(windowFilter{Exe: "Notepad"}).matches(b.wins[0]) || (windowFilter{Exe: "notepad", Title: "missing"}).matches(b.wins[0]) {
		t.Fatal("filter mismatch")
	}
}

func TestP0ChromePopup(t *testing.T) {
	main := agentctrl.WindowInfo{HWND: 1, Exe: "chrome.exe", ClassName: "Chrome_WidgetWin_1", Width: 1616, Height: 868, Focused: true}
	popup := main
	popup.HWND = 2
	popup.Width = 302
	popup.Height = 140
	b := &desktopMock{wins: []agentctrl.WindowInfo{main, popup}}
	b.allowLaunch = true
	s := New("test", b)
	r := s.executeTool(context.Background(), "app_open", json.RawMessage(`{"path":"chrome"}`))
	var res struct {
		Window agentctrl.WindowInfo `json:"window"`
	}
	if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &res) != nil || res.Window.HWND != 1 {
		t.Fatal(r)
	}
	popup = main
	popup.OwnerHWND = 3
	if mainCandidate(popup) {
		t.Fatal("owned popup")
	}
	popup.OwnerHWND = 0
	popup.ToolWindow = true
	if mainCandidate(popup) {
		t.Fatal("tool window")
	}
}

func TestP0Reuse(t *testing.T) {
	p := desktopParams{}
	p.Exe = "cmd.exe"
	w := agentctrl.WindowInfo{HWND: 9, PID: 10, Exe: "WindowsTerminal.exe", Title: "PowerShell", Focused: true}
	old := map[uint64]agentctrl.WindowInfo{9: w}
	if p.launchMatch(w, old, 42) {
		t.Fatal("unchanged host")
	}
	w.Title = "cmd.exe"
	if !p.launchMatch(w, old, 42) {
		t.Fatal("terminal reuse")
	}
	p.NewInstance = true
	if p.launchMatch(w, old, 42) {
		t.Fatal("new instance must be new")
	}
	p.NewInstance = false
	p.Exe = "notepad.exe"
	w.Exe = "Notepad.exe"
	w.Title = "first"
	old[9] = w
	w.Title = "second"
	if !p.launchMatch(w, old, 42) {
		t.Fatal("changed document")
	}
	w.Focused = false
	if p.launchMatch(w, old, 42) {
		t.Fatal("background update")
	}
}
