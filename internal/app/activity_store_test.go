//go:build windows

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"

	"kurumi/internal/agentctrl"
	"kurumi/internal/history"
	"kurumi/internal/mcpserver"
)

// Exercise the real HTTP handler, app lifecycle and SQLite writer without a desktop.
type historyBackend struct {
	mcpserver.Backend
	png string
}

func (b historyBackend) OnActivityChange(mcpserver.ActivitySnapshot) {}
func (b historyBackend) OnToolLog(string, string)                    {}
func (b historyBackend) CallAgent(_ context.Context, method string, _ any, out any) error {
	if method == agentctrl.MethodScreenCapture {
		*out.(*agentctrl.ScreenCaptureResult) = agentctrl.ScreenCaptureResult{DataBase64: b.png, Format: "png", MimeType: "image/png", Width: 2, Height: 2, ScreenWidth: 64, ScreenHeight: 64, Actual: &agentctrl.CaptureRegion{X: 8, Y: 9, Width: 32, Height: 32}}
	}
	return nil
}

func TestActivityStoreRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	b := historyBackend{png: base64.StdEncoding.EncodeToString(img.Bytes())}
	start := func() *App {
		a := newMockApp()
		a.mcpSrv = mcpserver.New("test", b)
		a.initHistory()
		if a.history == nil {
			t.Fatal(a.historyErr)
		}
		return a
	}
	a := start()
	call := func(tool, args string) {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)
		resp := httptest.NewRecorder()
		a.mcpSrv.Handler().ServeHTTP(resp, httptest.NewRequest("POST", "/mcp", strings.NewReader(body)))
		if resp.Code != 200 || strings.Contains(resp.Body.String(), `"isError":true`) {
			t.Fatal(resp.Body.String())
		}
	}
	run := a.history.RunID()
	call("screen_capture", "{}")
	a.cfg.HistoryScreenshots = true
	a.applyHistoryOptions()
	call("mouse_click", `{"x":12,"y":18}`)
	call("screen_capture", "{}")
	call("keyboard_type", `{"text":"private-test-string"}`)
	a.closeHistory()
	a = start()
	defer a.closeHistory()
	p, err := a.history.Query(history.Filter{RunID: run})
	if err != nil || p.Total != 4 || len(p.Rows) != 4 || p.Running != 0 || p.Failed != 0 || strings.Contains(fmt.Sprint(p.Rows), "private-test-string") {
		t.Fatalf("restart: %+v %v", p, err)
	}
	click := p.Rows[1]
	if click.Click == nil || *click.Click != [2]int{12, 18} {
		t.Fatal("lost click")
	}
	before, err := a.history.Frame(click.Key, true)
	if err != nil || before.Op.Image != "" {
		t.Fatal("screenshot saved before opt-in", err)
	}
	after, err := a.history.Frame(click.Key, false)
	if err != nil || after.Op.Image != b.png || after.Op.Region.X != 8 {
		t.Fatalf("screenshot not restored: %+v %v", after, err)
	}
	call("mouse_click", `{"x":18,"y":19}`)
	a.clearHistory(history.Filter{RunID: run}, false)
	if len(a.mcpSrv.Operations()) != 1 {
		t.Fatal("clearing previous run cleared live timeline")
	}
	stats, err := a.history.Stats()
	if err != nil || stats.Images != 0 || stats.Records != 1 {
		t.Fatal(stats, err)
	}
}

func TestInvalidHistoryDirectoryLeavesMCPAvailable(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "relative")
	a := newMockApp()
	a.mcpSrv = mcpserver.New("test", nil)
	a.initHistory()
	if a.history != nil || a.historyErr == "" {
		t.Fatal("expected memory fallback")
	}
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"session_status"}}`))
	a.mcpSrv.Handler().ServeHTTP(httptest.NewRecorder(), req)
	if len(a.mcpSrv.Operations()) != 1 {
		t.Fatal("unavailable storage disabled memory timeline")
	}
}
