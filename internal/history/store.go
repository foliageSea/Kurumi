package history

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"kurumi/internal/mcpserver"
)

const (
	queueSize        = 1024
	controlSlots     = 16
	queuedImageLimit = 32 << 20
	batchSize        = 50
)

var errQueueFull = errors.New("历史写入队列已满")

type request struct {
	flushOnly  bool
	op         mcpserver.Operation
	config     *Options
	result     chan error
	filter     Filter
	imagesOnly bool
}

type reservation struct {
	started int64
	image   bool
}

type Store struct {
	dir, runID string
	root       *os.Root
	lock       *os.File
	db         *sql.DB
	queue      chan request
	done       chan struct{}
	closeErr   error

	// Producers only hold mu for queue bookkeeping, never for I/O.
	mu         sync.Mutex
	opts       Options
	pending    map[uint64]reservation // reserve one completion slot per in-flight operation
	imageBytes int
	closed     bool
	err        error
}

func Open(dir, version string, opts Options) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, runID: rand.Text(), root: root, opts: opts, pending: make(map[uint64]reservation), queue: make(chan request, queueSize), done: make(chan struct{})}
	s.lock, err = root.OpenFile("writer.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		root.Close()
		return nil, err
	}
	if err = lockWriter(s.lock); err != nil {
		s.lock.Close()
		root.Close()
		return nil, fmt.Errorf("历史库正在使用或无法锁定: %w", err)
	}
	dsn := filepath.Join(dir, "activity.db") + "?_pragma=busy_timeout(1500)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	s.db, err = sql.Open("sqlite", dsn)
	if err == nil {
		s.db.SetMaxOpenConns(1)
		err = s.initialize(version)
	}
	if err != nil {
		if s.db != nil {
			s.db.Close()
		}
		s.lock.Close()
		root.Close()
		return nil, err
	}
	go s.writer(opts)
	return s, nil
}

func (s *Store) RunID() string { return s.runID }
func (s *Store) Err() error    { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *Store) report(err error) {
	if err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
	}
}

// Record receives both start and completion callbacks under the MCP lock.
// Bound retained images separately so screenshot bursts cannot exhaust memory.
func (s *Store) Record(op mcpserver.Operation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.opts.Enabled {
		return
	}
	if op.Ended.IsZero() {
		if len(s.queue)+len(s.pending)+2 > cap(s.queue)-controlSlots {
			s.err = errQueueFull
			return
		}
		s.pending[op.ID] = reservation{started: op.Started.UnixMilli(), image: s.opts.Screenshots}
		op.Image = ""
	} else {
		permit, ok := s.pending[op.ID]
		if !ok {
			return
		}
		delete(s.pending, op.ID)
		if !permit.image || !s.opts.Screenshots || op.Category != "截图" || op.Failure != "" {
			op.Image = ""
		}
		if len(op.Image) > queuedImageLimit-s.imageBytes {
			op.Image = ""
			s.err = errors.New("截图队列已满，已跳过图片")
		}
		s.imageBytes += len(op.Image)
	}
	if op.Click != nil {
		point := *op.Click
		op.Click = &point
	}
	s.queue <- request{op: op}
}

// Configure is ordered with operations. Disabling persistence abandons any
// in-flight completions and revoking screenshot consent is not retroactive.
func (s *Store) Configure(opts Options) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || opts == s.opts {
		return
	}
	if len(s.queue)+len(s.pending) >= cap(s.queue) {
		s.opts = Options{}
		clear(s.pending)
		s.err = errQueueFull
		return
	}
	if !opts.Enabled {
		clear(s.pending)
	} else if !opts.Screenshots {
		for id, pending := range s.pending {
			pending.image = false
			s.pending[id] = pending
		}
	}
	s.opts = opts
	s.queue <- request{config: &opts}
}

func (s *Store) QueueClear(f Filter, imagesOnly bool) <-chan error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make(chan error, 1)
	switch {
	case s.closed:
		result <- os.ErrClosed
	case len(s.queue)+len(s.pending) >= cap(s.queue):
		result <- errQueueFull
	default:
		// Mirror MCP ClearRange: cleared starts no longer produce completion callbacks.
		// Narrow text/category filters are evaluated by the writer, not by ClearRange.
		if (f.RunID == "" || f.RunID == s.runID) && (f.Category == "" || f.Category == "全部") && f.Query == "" {
			for id, p := range s.pending {
				if f.From != 0 && p.started < f.From || f.To != 0 && p.started >= f.To {
					continue
				}
				if imagesOnly {
					p.image = false
					s.pending[id] = p
				} else {
					delete(s.pending, id)
				}
			}
		}
		s.queue <- request{result: result, filter: f, imagesOnly: imagesOnly}
	}
	return result
}

// Flush waits for previously accepted operations. Called by background readers
// so switching to history immediately after a call shows its final state.
func (s *Store) Flush() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return os.ErrClosed
	}
	if len(s.queue)+len(s.pending) >= cap(s.queue) {
		s.mu.Unlock()
		return errQueueFull
	}
	result := make(chan error, 1)
	s.queue <- request{flushOnly: true, result: result}
	s.mu.Unlock()
	return <-result
}

func (s *Store) Clear(f Filter, imagesOnly bool) error { return <-s.QueueClear(f, imagesOnly) }

// Close stops new submissions and drains accepted work before releasing the lock.
func (s *Store) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	<-s.done
	return s.closeErr
}

func (s *Store) writer(opts Options) {
	defer close(s.done)
	s.report(errors.Join(s.cleanup(opts), s.orphans()))
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	batch := make([]mcpserver.Operation, 0, batchSize)
	commit := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := s.save(batch, opts)
		var n int
		for _, op := range batch {
			n += len(op.Image)
		}
		clear(batch)
		batch = batch[:0]
		s.mu.Lock()
		s.imageBytes -= n
		s.mu.Unlock()
		s.report(err)
		return err
	}
	for {
		select {
		case req, ok := <-s.queue:
			switch {
			case !ok:
				s.closeErr = errors.Join(commit(), s.complete(), s.db.Close(), s.lock.Close(), s.root.Close())
				return
			case req.config != nil:
				commit()
				opts = *req.config
				if !opts.Enabled {
					_, err := s.db.Exec(interruptSQL+" AND run_id=?", s.runID)
					s.report(err)
				}
				s.report(s.cleanup(opts))
			case req.flushOnly:
				req.result <- commit()
			case req.result != nil:
				err := commit()
				err = errors.Join(err, s.clear(req.filter, req.imagesOnly))
				s.report(err)
				req.result <- err
			default:
				batch = append(batch, req.op)
				if len(batch) == batchSize {
					commit()
				}
			}
		case <-ticker.C:
			commit()
		case <-hourly.C:
			commit()
			s.report(errors.Join(s.cleanup(opts), s.orphans()))
		}
	}
}
