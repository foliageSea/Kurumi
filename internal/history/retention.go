package history

import (
	"errors"
	"io/fs"
	"strings"
	"time"
)

const cleanupBatch = 256

// All mutations below run on the store's single writer goroutine, outside
// its record transactions. Delete the references first: a crash after commit
// can leave an orphan for the sweeper, never a saved row pointing to a file
// that we removed before a failed commit.
func (s *Store) purge(where string, args []any, marker string, n int64) error {
	var result error
	var cursor int64
	statement := `SELECT id,coalesce((SELECT relative_path FROM screenshots WHERE operation_id=operations.id AND status='saved'),'') FROM operations WHERE ` + where + ` AND id>? ORDER BY id LIMIT ?`
	if marker != "" {
		statement = `SELECT operation_id,relative_path FROM screenshots WHERE status='saved' AND ` + where + ` AND operation_id>? ORDER BY operation_id LIMIT ?`
	}
	for n > 0 {
		limit := min(int64(cleanupBatch), n)
		tx, err := s.db.Begin()
		if err != nil {
			return errors.Join(result, err)
		}
		// Keep the IN clause bounded even when clearing an entire database.
		rows, err := tx.Query(statement, append(args, cursor, limit)...)
		if err != nil {
			tx.Rollback()
			return errors.Join(result, err)
		}
		var ids []any
		var paths []string
		for rows.Next() {
			var id int64
			var path string
			if err = rows.Scan(&id, &path); err != nil {
				break
			}
			ids = append(ids, id)
			cursor = id
			if path != "" {
				paths = append(paths, path)
			}
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil || len(ids) == 0 {
			tx.Rollback()
			return errors.Join(result, err)
		}
		in := "(" + strings.Repeat("?,", len(ids)-1) + "?)"
		if marker == "" {
			_, err = tx.Exec(`DELETE FROM operations WHERE id IN `+in, ids...)
		} else {
			_, err = tx.Exec(`UPDATE screenshots SET status=?,file_size=0,relative_path='' WHERE operation_id IN `+in, append([]any{marker}, ids...)...)
		}
		if err != nil {
			tx.Rollback()
			return errors.Join(result, err)
		}
		if err = tx.Commit(); err != nil {
			return errors.Join(result, err)
		}
		for _, path := range paths {
			if e := s.removeImage(path); e != nil && result == nil {
				result = e
			}
		}
		if len(ids) < int(limit) {
			break
		}
		n -= int64(len(ids))
	}
	return result
}

func (s *Store) removeImage(path string) error {
	if !screenshotPath.MatchString(path) {
		return errors.New("拒绝删除无效的截图路径")
	}
	err := s.root.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

const unlimited = 1<<63 - 1

func (s *Store) clear(f Filter, imagesOnly bool) error {
	where, args := selection(f)
	if imagesOnly {
		return s.purge(`EXISTS (SELECT 1 FROM operations WHERE id=operation_id AND `+where+`)`, args, "deleted", unlimited)
	}
	err := s.purge(where, args, "", unlimited)
	return errors.Join(err, s.pruneRuns())
}

func (s *Store) pruneRuns() error {
	_, err := s.db.Exec(`DELETE FROM runs WHERE id<>? AND NOT EXISTS (SELECT 1 FROM operations WHERE run_id=runs.id)`, s.runID)
	return err
}

func (s *Store) cleanup(opts Options) error {
	now := time.Now()
	var result error
	if opts.Days > 0 {
		cutoff := now.AddDate(0, 0, -opts.Days).UnixMilli()
		result = s.purge(`started_at<?`, []any{cutoff}, "", unlimited)
	}
	result = errors.Join(result, s.limitRows(opts))
	if opts.ImageDays > 0 {
		cutoff := now.AddDate(0, 0, -opts.ImageDays).UnixMilli()
		err := s.purge(`captured_at<?`, []any{cutoff}, "expired", unlimited)
		result = errors.Join(result, err)
	}
	return errors.Join(result, s.pruneRuns(), s.limitImages(opts))
}

func (s *Store) limitRows(opts Options) error {
	if opts.MaxRows <= 0 {
		return nil
	}
	var total int64
	if err := s.db.QueryRow(`SELECT count(*) FROM operations`).Scan(&total); err != nil {
		return err
	}
	return s.purge("1", nil, "", total-int64(opts.MaxRows))
}

func (s *Store) limitImages(opts Options) error {
	if opts.ImageMB <= 0 {
		return nil
	}
	var bytes int64
	err := s.db.QueryRow(`SELECT coalesce(sum(file_size),0) FROM screenshots WHERE status='saved'`).Scan(&bytes)
	excess := bytes - (int64(opts.ImageMB) << 20)
	if err != nil || excess <= 0 {
		return err
	}
	// Count the shortest prefix that satisfies the byte ceiling.
	rows, err := s.db.Query(`SELECT file_size FROM screenshots WHERE status='saved' ORDER BY operation_id`)
	if err != nil {
		return err
	}
	var n int64
	for excess > 0 && rows.Next() {
		var size int64
		if err = rows.Scan(&size); err != nil {
			break
		}
		excess -= size
		n++
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	return s.purge("1", nil, "evicted", n)
}

// Sweep only files matching the exact writer format. Do not follow symlinks,
// descend into arbitrary trees or remove user-provided files in this folder.
func (s *Store) orphans() error {
	rows, err := s.db.Query(`SELECT relative_path FROM screenshots WHERE status='saved'`)
	if err != nil {
		return err
	}
	live := make(map[string]bool)
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			break
		}
		live[path] = true
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	return fs.WalkDir(s.root.FS(), "screenshots", func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "screenshots" {
				if _, err := time.Parse("2006-01-02", strings.TrimPrefix(path, "screenshots/")); err != nil {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !live[path] && d.Type().IsRegular() && screenshotPath.MatchString(path) {
			return s.removeImage(path)
		}
		return nil
	})
}
