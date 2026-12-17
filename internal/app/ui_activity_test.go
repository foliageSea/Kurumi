//go:build windows

package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"kurumi/internal/history"
	"kurumi/internal/mcpserver"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestActivityWindow(t *testing.T) {
	a := newMockApp()
	a.mcpSrv = mcpserver.New("test", nil)
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("操作记录")
	if !tt.HasText("等待 Agent 调用 Kurumi MCP") {
		t.Fatal(tt.Texts())
	}
	for _, name := range []string{"mouse_click", "keyboard_type", "browser_open"} {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"%s","arguments":{}}}`, name)
		a.mcpSrv.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", strings.NewReader(body)))
	}
	tt.Frame()
	if !tt.HasText("3/3") {
		t.Fatal(tt.Texts())
	}
	for _, label := range []string{"操作后", "跟随中", "错误码：TOOL_ERROR"} {
		rect, ok := tt.Find(label)
		if !ok || rect.X+rect.W > mainWindowWidth || rect.Y+rect.H > mainWindowHeight-30 {
			t.Errorf("%s: %+v %t", label, rect, ok)
		}
	}
	click("操作前")
	if !a.timeline.before {
		t.Fatal("frame side reset")
	}
	click("回放")
	if a.timeline.next.IsZero() || a.timeline.selected != 1 {
		t.Fatalf("playback did not start: %+v", a.timeline)
	}
	a.timeline.next = time.Now().Add(-time.Second)
	tt.Frame()
	if a.timeline.selected != 2 {
		t.Fatal("playback did not advance")
	}
	click("暂停")
	click("桌面")
	if !tt.HasText("2/2") {
		t.Fatal(tt.Texts())
	}
	click("上一步")
	if a.timeline.selected != 1 {
		t.Fatal("previous")
	}
	click("下一步")
	if a.timeline.selected != 2 {
		t.Fatal("next")
	}
	click("跟随最新")
	if a.timeline.selected != 0 {
		t.Fatal("follow latest")
	}
	click("全部")
	for range 10 {
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"session_status"}}`
		a.mcpSrv.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", strings.NewReader(body)))
	}
	tt.Frame()
	tt.Frame()
	a.timeline.scroll.Y = 0
	tt.Frame()
	search, found := tt.Find("搜索操作")
	status, ok := tt.Find("失败")
	if !found || !ok || status.W == 0 || status.X+status.W > search.X+search.W-16 {
		t.Fatalf("missing scrollbar gutter: search=%+v status=%+v", search, status)
	}
	tt.SetDark(true)
	tt.Frame()
	click("清空记录")
	if len(a.mcpSrv.Operations()) != 13 || !tt.HasText("确认清空") {
		t.Fatal("clear must require confirmation")
	}
	click("取消")
	click("清空记录")
	click("确认清空")
	if len(a.mcpSrv.Operations()) != 0 || !tt.HasText("等待 Agent 调用 Kurumi MCP") {
		t.Fatal(tt.Texts())
	}
}

func TestActivityArchiveScopes(t *testing.T) {
	day := time.Date(2026, 12, 16, 17, 22, 0, 0, time.Local)
	midnight := time.Date(2026, 12, 16, 0, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		scope    string
		from, to int
	}{{"今天", 0, 1}, {scopeDay, 0, 1}, {"昨天", -1, 0}, {"最近 7 天", -6, 1}, {"最近 30 天", -29, 1}} {
		h := activityArchive{scope: tc.scope, day: day}
		f, ok := h.bounds()
		if !ok || f.From != midnight.AddDate(0, 0, tc.from).UnixMilli() || f.To != midnight.AddDate(0, 0, tc.to).UnixMilli() {
			t.Fatalf("%s: %+v", tc.scope, f)
		}
	}
	h := activityArchive{scope: scopeRun}
	if _, ok := h.bounds(); ok {
		t.Fatal("missing run must not become unfiltered")
	}
	h.runs = &activityRuns{ids: map[string]string{"selected": "real-id"}}
	h.run = "selected"
	if f, ok := h.bounds(); !ok || f.RunID != "real-id" {
		t.Fatal(f)
	}
}

func TestActivityArchiveWindow(t *testing.T) {
	a := newMockApp()
	a.page = pageActivity
	d := time.Date(2026, 12, 16, 17, 22, 0, 0, time.Local)
	pg := &activityPage{}
	row := func(key int64, seq uint64, run string, day time.Time) history.Row {
		return history.Row{Key: key, RunID: run, Operation: mcpserver.Operation{ID: seq, Started: day, Ended: day.Add(time.Second), Title: "检查会话", Tool: "session_status"}}
	}
	pg.setRows(history.Page{Total: 10000, Failed: 3210, Older: true, Newer: true, Rows: []history.Row{row(11, 1, "a", d), row(12, 2, "a", d), row(13, 1, "b", d), row(14, 2, "b", d.AddDate(0, 0, 1))}})
	s := &a.timeline
	s.archive = activityArchive{scope: scopeAll, page: pg, frame: &activityFrame{key: 14, frame: history.Frame{Message: "截图已过期"}}}
	if !s.divider(0) || s.divider(1) || !s.divider(2) || !s.divider(3) {
		t.Fatal("run/day dividers")
	}
	if pg.ops[3].ID != 14 || pg.data.Rows[3].ID != 2 {
		t.Fatal("duplicate per-run sequence used as widget key")
	}
	a.history = new(history.Store) // Preload UI data only; the tester has no main-thread dispatcher.
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	for _, label := range []string{"本页 4 条", "较早", "较新", "截图已过期", "跟随最新", "清空记录"} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X+r.W > mainWindowWidth || r.Y+r.H > mainWindowHeight-30 {
			t.Fatalf("%s: %+v %v", label, r, tt.Texts())
		}
	}
	s.archive.runs = &activityRuns{names: []string{"26-12-16 17:22 · 100"}, ids: map[string]string{"26-12-16 17:22 · 100": "b"}}
	s.archive.run = s.archive.runs.names[0]
	s.archive.day = d
	for _, scope := range []string{scopeRun, scopeDay} {
		s.archive.scope = scope
		tt.Frame()
		if r, ok := tt.Find("清空记录"); !ok || r.W < 55 || r.X+r.W > mainWindowWidth {
			t.Errorf("%s toolbar overflow: %+v", scope, r)
		}
	}
	if err := tt.Click("跟随最新"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.archived() || s.archive.page != nil || s.archive.frame != nil || s.selected != 0 {
		t.Fatal("stale history after follow")
	}
}
