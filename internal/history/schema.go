package history

import (
	"fmt"
	"time"
)

const schemaV1 = `
CREATE TABLE runs (
 id TEXT PRIMARY KEY, started_at INTEGER NOT NULL, ended_at INTEGER,
 app_version TEXT NOT NULL, status TEXT NOT NULL
);
CREATE TABLE operations (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 run_id TEXT NOT NULL REFERENCES runs(id), session_key TEXT NOT NULL, sequence INTEGER NOT NULL,
 started_at INTEGER NOT NULL, ended_at INTEGER, duration_us INTEGER NOT NULL DEFAULT 0,
 category TEXT NOT NULL, tool TEXT NOT NULL, title TEXT NOT NULL, summary TEXT NOT NULL,
 status TEXT NOT NULL, error_code TEXT NOT NULL DEFAULT '', click_x INTEGER, click_y INTEGER,
 UNIQUE(run_id,sequence)
);
CREATE INDEX op_time ON operations(started_at,id);
CREATE INDEX op_category ON operations(category,started_at);
CREATE INDEX op_status ON operations(status,started_at);
CREATE INDEX op_frame ON operations(run_id,session_key,category,id);
CREATE TABLE screenshots (
 operation_id INTEGER PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
 relative_path TEXT NOT NULL, captured_at INTEGER NOT NULL, file_size INTEGER NOT NULL,
 format TEXT NOT NULL, region_x INTEGER NOT NULL, region_y INTEGER NOT NULL,
 region_width INTEGER NOT NULL, region_height INTEGER NOT NULL, status TEXT NOT NULL
);
CREATE INDEX image_time ON screenshots(status,captured_at);
CREATE INDEX image_size ON screenshots(status,operation_id,file_size);
CREATE INDEX op_tools ON operations(run_id,tool,id);
PRAGMA user_version=1;`

// Never assign an inferred duration or success to an unfinished operation.
const interruptSQL = `UPDATE operations SET status='interrupted', error_code='INTERRUPTED',
 ended_at=started_at WHERE status='running'`

func (s *Store) initialize(version string) error {
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return err
	}
	if mode != "wal" {
		return fmt.Errorf("history: SQLite WAL unavailable (%s)", mode)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var schema int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	switch schema {
	case 0:
		if _, err = tx.Exec(schemaV1); err != nil {
			return err
		}
	case 1:
	default:
		return fmt.Errorf("history: unsupported schema %d", schema)
	}
	// The process lock excludes a second live writer while recovering stale runs.
	if _, err = tx.Exec(interruptSQL); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE runs SET status='interrupted' WHERE status='running'`); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO runs(id,started_at,app_version,status) VALUES(?,?,?,'running')`, s.runID, time.Now().UnixMilli(), version); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) complete() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(interruptSQL+" AND run_id=?", s.runID); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE runs SET status='completed', ended_at=? WHERE id=?`, time.Now().UnixMilli(), s.runID); err != nil {
		return err
	}
	return tx.Commit()
}
