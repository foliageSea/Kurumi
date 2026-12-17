package history

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kurumi/internal/mcpserver"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func openStore(t *testing.T, dir string, opts Options) *Store {
	t.Helper()
	s, err := Open(dir, "test", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestStoreRestartAndRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "历史 记录")
	opts := Options{Enabled: true, Screenshots: true}
	s := openStore(t, dir, opts)
	if other, err := Open(dir, "test", opts); err == nil {
		other.Close()
		t.Fatal("second writer could corrupt live run")
	}
	op := mcpserver.Operation{ID: 1, Started: time.Now(), Tool: "desktop_inspect", Category: "截图"}
	s.Record(op)
	op.Ended = op.Started.Add(411 * time.Microsecond)
	op.Image = tinyPNG
	s.Record(op)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.Clear(Filter{}, false), os.ErrClosed) {
		t.Fatal("clear accepted after close")
	}

	// Simulate the two running markers left behind after an unclean exit.
	db, err := sql.Open("sqlite", filepath.Join(dir, "activity.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE runs SET status='running',ended_at=NULL;
INSERT INTO operations(run_id,session_key,sequence,started_at,category,tool,title,summary,status)
SELECT id,'1',2,1,'窗口','window_wait','等待窗口','','running' FROM runs`)
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	s2 := openStore(t, dir, opts)
	if s2.RunID() == s.RunID() {
		t.Fatal("run id reused")
	}
	page, err := s2.Query(Filter{RunID: s.RunID()})
	if err != nil || len(page.Rows) != 2 || page.Rows[1].Failure != "INTERRUPTED" || page.Running != 0 {
		t.Fatalf("invalid recovery: %+v %v", page, err)
	}
	f, err := s2.Frame(page.Rows[0].Key, false)
	if err != nil || f.Op.Image != tinyPNG {
		t.Fatalf("screenshot was not persisted: %+v %v", f, err)
	}
	var state string
	if err = s2.db.QueryRow("SELECT status FROM runs WHERE id=?", s.RunID()).Scan(&state); err != nil || state != "interrupted" {
		t.Fatalf("stale run: %v %v", state, err)
	}
}

func TestStoreConfigurationAndRangeBarrier(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Enabled: true, Screenshots: true})
	start := time.Now().Truncate(time.Millisecond)
	begin := func(id uint64) mcpserver.Operation {
		op := mcpserver.Operation{ID: id, Category: "截图", Started: start.Add(time.Duration(id) * time.Second)}
		s.Record(op)
		return op
	}
	end := func(op mcpserver.Operation) {
		op.Ended = op.Started.Add(time.Millisecond)
		op.Image = tinyPNG
		s.Record(op)
	}
	a, b, c := begin(1), begin(2), begin(3)
	deleted := s.QueueClear(Filter{RunID: s.RunID(), From: b.Started.UnixMilli(), To: c.Started.UnixMilli()}, false)
	images := s.QueueClear(Filter{To: b.Started.UnixMilli()}, true)
	if len(s.pending) != 2 || s.pending[1].image || !s.pending[3].image {
		t.Fatal("wrong pending reservations")
	}
	end(c)
	end(b)
	end(a)
	if err := errors.Join(<-deleted, <-images); err != nil {
		t.Fatal(err)
	}
	d := begin(4)
	s.Configure(Options{})
	end(d)
	end(begin(5))
	s.Configure(Options{Enabled: true})
	end(begin(6))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	p, err := s.Query(Filter{})
	if err != nil || p.Total != 4 || p.Rows[1].ID != 3 || p.Rows[2].Failure != "INTERRUPTED" || p.Rows[3].ID != 6 {
		t.Fatalf("unexpected rows: %+v %v", p, err)
	}
	st, err := s.Stats()
	if err != nil || st.Images != 1 {
		t.Fatalf("image policy: %+v %v", st, err)
	}
}

func TestStoreQueueBoundedDuringStall(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Enabled: true})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	// Hold the only database connection so the writer cannot drain the queue.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 2 * queueSize {
			op := mcpserver.Operation{ID: uint64(i + 1), Started: time.Now()}
			s.Record(op)
			op.Ended = time.Now()
			s.Record(op)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Record blocked on disk")
	}
	if !errors.Is(s.Err(), errQueueFull) {
		t.Fatal("dropped records not reported")
	}
	ch := s.QueueClear(Filter{}, false)
	tx.Rollback()
	if err = <-ch; err != nil {
		t.Fatal(err)
	}
	p, err := s.Query(Filter{})
	if err != nil || p.Total != 0 {
		t.Fatal("records survived clear", err)
	}
}

func TestStoreImageErrorKeepsMetadata(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Enabled: true, Screenshots: true})
	op := mcpserver.Operation{ID: 1, Started: time.Now(), Category: "截图"}
	s.Record(op)
	op.Ended = time.Now()
	op.Image = "invalid"
	s.Record(op)
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats()
	if err != nil || st.Records != 1 || st.Images != 0 || s.Err() == nil {
		t.Fatalf("image failure: %+v %v %v", st, err, s.Err())
	}
}
