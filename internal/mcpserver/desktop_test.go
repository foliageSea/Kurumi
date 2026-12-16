package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"kurumi/internal/agentctrl"
	"os"
	"path/filepath"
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

type focusRetryMock struct {
	desktopMock
	attempts int
	mode     string
}

func (b *focusRetryMock) CallAgent(ctx context.Context, method string, p, out any) error {
	if method == agentctrl.MethodWindowFocus {
		b.attempts++
		if b.mode == "offline" {
			return errors.New("offline")
		}
		if b.attempts == 1 || b.mode == "denied" {
			if b.mode == "replacement" {
				b.wins[0].PID++
			}
			if b.mode == "late" {
				b.wins[0].Focused = true
			}
			return errors.New("FOCUS_NOT_ACQUIRED: test")
		}
		b.wins[0].Focused = true
	}
	return b.desktopMock.CallAgent(ctx, method, p, out)
}

func TestBrowserFocusRetry(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		calls int
		want  string
	}{{"retry", 2, ""}, {"late", 1, ""}, {"denied", 3, "FOCUS_NOT_ACQUIRED"}, {"replacement", 1, "HWND_NOT_FOUND"}, {"offline", 1, "offline"}, {"cancel", 0, "context canceled"}} {
		t.Run(tc.mode, func(t *testing.T) {
			w := agentctrl.WindowInfo{HWND: 12, PID: 76, Exe: "chrome.exe", ClassName: "Chrome_WidgetWin_1"}
			b := &focusRetryMock{mode: tc.mode}
			b.allowLaunch = true
			b.wins = []agentctrl.WindowInfo{w}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.mode == "cancel" {
				cancel()
			}
			got, err := New("test", b).focusBrowser(ctx, w)
			if b.attempts != tc.calls || (tc.want == "" && (err != nil || !got.Focused)) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatal(got, err, b.attempts)
			}
			for _, method := range b.calls {
				if method != agentctrl.MethodWindowList && method != agentctrl.MethodWindowFocus {
					t.Fatal(method)
				}
			}
		})
	}
}
func TestBrowserFocusAfterTitle(t *testing.T) {
	w := agentctrl.WindowInfo{HWND: 17, PID: 76, Exe: "chrome.exe", ClassName: "Chrome_WidgetWin_1", Title: "Example Domain"}
	b := &focusRetryMock{mode: "late"}
	b.allowLaunch = true
	b.wins = []agentctrl.WindowInfo{w}
	w.Focused = true
	got, err := New("test", b).verifyBrowserFocus(context.Background(), w)
	if err != nil || !got.Focused || b.attempts != 1 {
		t.Fatal(got, err, b.attempts)
	}
}

func TestInteractiveCMD(t *testing.T) {
	p := desktopParams{}
	p.Path = "CMD"
	if !interactiveCMD(p) {
		t.Fatal("cmd not recognized")
	}
	p.Args = []string{"/K"}
	if !interactiveCMD(p) {
		t.Fatal("interactive /K")
	}
	for _, args := range [][]string{{"/c", "echo test"}, {"/k", "echo test"}, {";"}} {
		p.Args = args
		if interactiveCMD(p) {
			t.Fatal(args)
		}
	}
	p.Args = nil
	p.Path = "other/cmd.exe"
	if interactiveCMD(p) {
		t.Fatal("custom executable")
	}
}
func TestCMDHostReuse(t *testing.T) {
	w := agentctrl.WindowInfo{HWND: 88, PID: 42, Exe: "WindowsTerminal.exe", ClassName: "CASCADIA_HOSTING_WINDOW_CLASS", Title: cmdTabTitle, Focused: true}
	other := w
	other.HWND = 89
	other.Title = "PowerShell 7"
	if cmdHost(other) {
		t.Fatal("unrelated terminal")
	}
	b := &desktopMock{wins: []agentctrl.WindowInfo{other, w}}
	b.allowLaunch = true
	r := New("test", b).executeTool(context.Background(), "app_open", json.RawMessage(`{"path":"cmd"}`))
	var out struct {
		Window agentctrl.WindowInfo
		Reused bool
	}
	if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &out) != nil || out.Window.HWND != 88 || !out.Reused || len(b.calls) != 1 {
		t.Fatal(r, b.calls)
	}
	w.OwnerHWND = 3
	if cmdHost(w) {
		t.Fatal("owned dialog")
	}
}

type terminalLaunchMock struct {
	desktopMock
	launched agentctrl.AppLaunchParams
}

func (b *terminalLaunchMock) CallAgent(ctx context.Context, method string, p, out any) error {
	if method == agentctrl.MethodAppLaunch {
		b.launched = p.(agentctrl.AppLaunchParams)
		b.wins = append(b.wins, agentctrl.WindowInfo{HWND: 7, PID: 42, Exe: "WindowsTerminal.exe", ClassName: "CASCADIA_HOSTING_WINDOW_CLASS", Title: cmdTabTitle, Focused: true})
	}
	return b.desktopMock.CallAgent(ctx, method, p, out)
}

func TestCMDLaunchAndReuse(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("SystemRoot", dir)
	alias := filepath.Join(dir, "Microsoft", "WindowsApps", "wt.exe")
	if err := os.MkdirAll(filepath.Dir(alias), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, nil, 0700); err != nil {
		t.Fatal(err)
	}
	b := &terminalLaunchMock{}
	b.allowLaunch = true
	s := New("test", b)
	for _, reuse := range []bool{false, true} {
		r := s.executeTool(context.Background(), "app_open", json.RawMessage(`{"path":"cmd.exe","timeout_ms":500}`))
		var got struct {
			Reused, Launched bool
			Window           agentctrl.WindowInfo
		}
		if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &got) != nil || got.Reused != reuse || got.Launched == reuse || got.Window.HWND != 7 {
			t.Fatal(r)
		}
	}
	if b.launched.Path != alias || len(b.wins) != 1 || b.launched.Args[len(b.launched.Args)-1] != filepath.Join(dir, "System32", "cmd.exe") {
		t.Fatal(b.launched)
	}
}
