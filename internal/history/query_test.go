package history

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"kurumi/internal/mcpserver"
)

func queryFixture(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir(), "test", Options{Enabled: true, Screenshots: true, Days: 30, MaxRows: 50000, ImageDays: 7, ImageMB: 512})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	// Wait for startup recovery and orphan cleanup before creating fixtures.
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	return s
}

func seedOperation(s *Store, op mcpserver.Operation) {
	s.Record(mcpserver.Operation{ID: op.ID, Session: op.Session, Started: op.Started, Tool: op.Tool, Title: op.Title, Category: op.Category, Click: op.Click, Summary: op.Summary})
	s.Record(op)
}

func TestQueryCursorAndScope(t *testing.T) {
	s := queryFixture(t)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	for i := range 305 {
		ts := start.Add(time.Duration(i) * time.Millisecond)
		op := mcpserver.Operation{ID: uint64(i + 1), Session: "test", Started: ts, Ended: ts.Add(850 * time.Microsecond), Category: "桌面", Tool: "mouse_click", Title: "鼠标点击", Click: &[2]int{i, i + 1}}
		if i%10 == 0 {
			op.Failure = "TOOL_ERROR"
		}
		seedOperation(s, op)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	query := func(f Filter) Page {
		t.Helper()
		p, err := s.Query(f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := query(Filter{RunID: s.RunID(), Query: "MOUSE_CLICK"})
	if p.Total != 305 || p.Failed != 31 || p.Running != 0 || len(p.Rows) != 100 || !p.Older || p.Newer {
		t.Fatalf("totals=%d failed=%d page=%d", p.Total, p.Failed, len(p.Rows))
	}
	r := p.Rows[0]
	if r.ID != 206 || r.Ended.Sub(r.Started) != 850*time.Microsecond || r.Click == nil || *r.Click != [2]int{205, 206} {
		t.Fatalf("row=%+v", r)
	}
	older := query(Filter{Before: r.Key})
	if len(older.Rows) != 100 || !older.Newer || !older.Older || older.Rows[0].ID != 106 {
		t.Fatal("previous window")
	}
	newer := query(Filter{After: older.Rows[99].Key})
	if len(newer.Rows) != 100 || newer.Rows[0].Key != r.Key || newer.Newer {
		t.Fatal("next window")
	}
	if query(Filter{Query: "%"}).Total != 0 || query(Filter{Query: "_", Category: "异常"}).Total != 31 {
		t.Fatal("search should be literal")
	}
	scope := Filter{From: start.UnixMilli() + 5, To: start.UnixMilli() + 15, Category: "桌面"}
	if q := query(scope); q.Total != 10 || q.Rows[0].ID != 6 || q.Rows[9].ID != 15 {
		t.Fatal("date boundary")
	}
	if err := s.Clear(scope, false); err != nil {
		t.Fatal(err)
	}
	if query(scope).Total != 0 || query(Filter{}).Total != 295 {
		t.Fatal("scoped deletion")
	}
	runs, err := s.Runs()
	if err != nil || len(runs) != 1 || runs[0].ID != s.RunID() {
		t.Fatal(runs, err)
	}
	if err := s.cleanup(Options{MaxRows: 20}); err != nil {
		t.Fatal(err)
	}
	if q := query(Filter{}); q.Total != 20 || q.Rows[0].ID != 286 {
		t.Fatal("retention should delete oldest first")
	}
	if _, err := s.db.Exec(`UPDATE operations SET started_at=0 WHERE sequence=300`); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanup(Options{Days: 1}); err != nil {
		t.Fatal(err)
	}
	if q := query(Filter{}); q.Total != 19 {
		t.Fatal("expired row still visible")
	}
}

func TestScreenshotBoundariesAndRetention(t *testing.T) {
	s := queryFixture(t)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	for i, tool := range []string{"screen_capture", "desktop_inspect", "mouse_click", "screen_capture", "session_stop", "mouse_click", "screen_capture"} {
		ts := start.Add(time.Duration(i) * time.Second)
		op := mcpserver.Operation{ID: uint64(i + 1), Session: "A", Started: ts, Ended: ts.Add(5 * time.Millisecond), Category: "桌面", Tool: tool, Title: "操作"}
		if tool == "screen_capture" || tool == "desktop_inspect" {
			op.Category = "截图"
			op.Region.Width = 120
			op.Image = png
		}
		if i == 6 {
			op.Session = "B"
		}
		seedOperation(s, op)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	p, err := s.Query(Filter{})
	if err != nil || len(p.Rows) != 7 {
		t.Fatal(err, len(p.Rows))
	}
	frame := func(i int, before bool) Frame {
		t.Helper()
		f, err := s.Frame(p.Rows[i-1].Key, before)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := frame(3, true); f.Op.Image != png || f.Op.ID != 2 || f.Op.Region.Width != 120 {
		t.Fatalf("before %+v", f)
	}
	if frame(3, false).Op.ID != 4 || frame(4, false).Op.ID != 4 || frame(6, true).Op.ID != 0 || frame(6, false).Op.ID != 0 {
		t.Fatal("session boundary mismatch")
	}
	stats, err := s.Stats()
	raw, _ := base64.StdEncoding.DecodeString(png)
	if err != nil || stats.Images != 4 || stats.Records != 7 || stats.ImageBytes != 4*int64(len(raw)) || stats.DBBytes == 0 {
		t.Fatal(stats, err)
	}
	var path string
	if err := s.db.QueryRow(`SELECT relative_path FROM screenshots WHERE operation_id=?`, p.Rows[1].Key).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := s.orphans(); err != nil {
		t.Fatal(err)
	}
	if f := frame(3, true); f.Op.Image != png {
		t.Fatal("sweeper deleted a live image")
	}
	if err := s.Clear(Filter{Query: "desktop_inspect"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.root.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("deleted image still on disk", err)
	}
	if frame(3, false).Op.Image != png {
		t.Fatal("cleared an unrelated image")
	}
	if f := frame(3, true); f.Message != "截图已删除" || f.Op.ID != 2 || f.Op.Image != "" {
		t.Fatal("deleted marker lost", f)
	}
	if _, err := s.db.Exec(`UPDATE screenshots SET file_size=1048576 WHERE status='saved'`); err != nil {
		t.Fatal(err)
	}
	if err := s.limitImages(Options{ImageMB: 2}); err != nil {
		t.Fatal(err)
	}
	if f := frame(1, false); f.Message != "截图已自动清理" {
		t.Fatal(f)
	}
	if _, err := s.db.Exec(`UPDATE screenshots SET captured_at=0 WHERE status='saved'`); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanup(Options{ImageDays: 1}); err != nil {
		t.Fatal(err)
	}
	if f := frame(3, false); !strings.Contains(f.Message, "过期") {
		t.Fatal(f)
	}
	if err := s.Clear(Filter{}, false); err != nil {
		t.Fatal(err)
	}
	if stats, err := s.Stats(); err != nil || stats.Records != 0 || stats.Images != 0 {
		t.Fatal(stats, err)
	}
}

func TestScreenshotOrphans(t *testing.T) {
	s := queryFixture(t)
	dir := "screenshots/2025-12-31"
	if err := s.root.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%s/%032x", dir, 7)
	for _, path := range []string{name + ".png", name + "xpng", dir + "/personal.jpg"} {
		if err := s.root.WriteFile(path, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.orphans(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.root.Stat(name + ".png"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("orphan still present", err)
	}
	for _, path := range []string{name + "xpng", dir + "/personal.jpg", "activity.db"} {
		if _, err := s.root.Stat(path); err != nil {
			t.Fatal(path, err)
		}
	}
	if s.removeImage("../bad.jpg") == nil || s.removeImage("activity.db") == nil {
		t.Fatal("unsafe path accepted")
	}
}
