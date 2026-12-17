package history

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"

	"kurumi/internal/mcpserver"
)

func (s *Store) save(batch []mcpserver.Operation, opts Options) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var paths []string
	defer func() {
		for _, path := range paths {
			s.report(s.removeImage(path))
		}
	}()
	for _, op := range batch {
		if op.Ended.IsZero() {
			var x, y any
			if op.Click != nil {
				x = op.Click[0]
				y = op.Click[1]
			}
			_, err = tx.Exec(`INSERT INTO operations(run_id,session_key,sequence,started_at,category,tool,title,summary,status,click_x,click_y)
VALUES(?,?,?,?,?,?,?,?,'running',?,?)`, s.runID, op.Session, op.ID, op.Started.UnixMilli(), op.Category, op.Tool, op.Title, op.Summary, x, y)
			if err != nil {
				return err
			}
			continue
		}
		state := "success"
		if op.Failure != "" {
			state = "failed"
		}
		// UPDATE only: a completed operation must not resurrect a deleted row.
		var key int64
		err = tx.QueryRow(`UPDATE operations SET status=?,ended_at=?,duration_us=?,error_code=?
WHERE run_id=? AND sequence=? AND status='running' RETURNING id`, state, op.Ended.UnixMilli(), max(0, op.Ended.Sub(op.Started).Microseconds()), op.Failure, s.runID, op.ID).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if op.Category == "截图" && op.Failure == "" {
			name, err := s.saveImage(tx, key, op, opts.Screenshots)
			if name != "" {
				paths = append(paths, name)
			}
			if err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	images := len(paths) > 0
	paths = nil
	err = s.limitRows(opts)
	if images {
		return errors.Join(err, s.limitImages(opts))
	}
	return err
}

func (s *Store) saveImage(tx *sql.Tx, key int64, op mcpserver.Operation, enabled bool) (string, error) {
	state := "disabled"
	var path, format string
	var size int
	if enabled {
		state = "skipped"
		if op.Image != "" {
			var err error
			path, format, size, err = s.writeImage(op)
			if err != nil {
				s.report(err)
			} else {
				state = "saved"
			}
		}
	}
	r := op.Region
	_, err := tx.Exec(`INSERT INTO screenshots(operation_id,relative_path,captured_at,file_size,format,region_x,region_y,region_width,region_height,status)
VALUES(?,?,?,?,?,?,?,?,?,?)`, key, path, op.Ended.UnixMilli(), size, format, r.X, r.Y, r.Width, r.Height, state)
	return path, err
}

// Files are created exclusively and closed before the index transaction commits.
// After a crash the startup sweep collects files without committed references.
func (s *Store) writeImage(op mcpserver.Operation) (string, string, int, error) {
	data, err := base64.StdEncoding.DecodeString(op.Image)
	if err != nil {
		return "", "", 0, err
	}
	format := "jpg"
	switch http.DetectContentType(data) {
	case "image/png":
		format = "png"
	case "image/jpeg":
	default:
		return "", "", 0, errors.New("截图格式无效")
	}
	dir := "screenshots/" + op.Ended.Local().Format("2006-01-02")
	if err := s.root.MkdirAll(dir, 0700); err != nil {
		return "", "", 0, err
	}
	var id [16]byte
	rand.Read(id[:])
	name := fmt.Sprintf("%s/%x.%s", dir, id, format)
	f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", "", 0, err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return "", "", 0, errors.Join(err, s.removeImage(name))
	}
	return name, format, len(data), nil
}
