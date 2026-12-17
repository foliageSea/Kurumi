package history

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"
)

const pageSize = 100

// Queries and deletion share the same selection rules. Cursors affect only
// the page, not its totals or the set to be cleared.
func selection(f Filter) (string, []any) {
	var args []any
	where := "1"
	add := func(expr string, v any) { where += " AND " + expr; args = append(args, v) }
	if f.RunID != "" {
		add("run_id=?", f.RunID)
	}
	if f.From != 0 {
		add("started_at>=?", f.From)
	}
	if f.To != 0 {
		add("started_at<?", f.To)
	}
	switch f.Category {
	case "", "全部":
	case "异常":
		where += " AND status IN ('failed','interrupted')"
	default:
		add("category=?", f.Category)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add(`instr(lower(title || ' ' || tool || ' ' || summary || ' ' || error_code), lower(?))>0`, q)
	}
	return where, args
}

func (s *Store) Query(f Filter) (Page, error) {
	var p Page
	if err := s.Flush(); err != nil {
		return p, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	where, args := selection(f)
	var first, last int64
	err = tx.QueryRow(`SELECT count(*),count(*) FILTER(WHERE status IN ('failed','interrupted')),
count(*) FILTER(WHERE status='running'),coalesce(min(id),0),coalesce(max(id),0)
FROM operations WHERE `+where, args...).Scan(&p.Total, &p.Failed, &p.Running, &first, &last)
	if err != nil || p.Total == 0 {
		return p, err
	}
	order := " DESC"
	if f.Before != 0 {
		where += " AND id<?"
		args = append(args, f.Before)
	}
	if f.After != 0 {
		where += " AND id>?"
		args = append(args, f.After)
		order = " ASC"
	}
	rows, err := tx.Query(`SELECT id,run_id,session_key,sequence,started_at,ended_at,duration_us,category,tool,title,summary,error_code,click_x,click_y
FROM operations WHERE `+where+` ORDER BY id`+order+` LIMIT ?`, append(args, pageSize)...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Row
		var start, duration int64
		var end, x, y sql.NullInt64
		if err := rows.Scan(&r.Key, &r.RunID, &r.Session, &r.ID, &start, &end, &duration, &r.Category, &r.Tool, &r.Title, &r.Summary, &r.Failure, &x, &y); err != nil {
			return Page{}, err
		}
		r.Started = time.UnixMilli(start)
		if end.Valid {
			r.Ended = time.UnixMilli(end.Int64)
			if duration > 0 {
				r.Ended = r.Started.Add(time.Duration(duration) * time.Microsecond)
			}
		}
		if x.Valid && y.Valid {
			r.Click = &[2]int{int(x.Int64), int(y.Int64)}
		}
		p.Rows = append(p.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if f.After == 0 {
		slices.Reverse(p.Rows)
	}
	if len(p.Rows) > 0 {
		p.Older = first < p.Rows[0].Key
		p.Newer = last > p.Rows[len(p.Rows)-1].Key
	} else {
		p.Older = f.After > first
		p.Newer = f.Before != 0 && f.Before < last
	}
	return p, nil
}

func (s *Store) Runs() ([]Run, error) {
	if err := s.Flush(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,started_at FROM runs WHERE EXISTS (SELECT 1 FROM operations WHERE run_id=runs.id) ORDER BY started_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []Run
	for rows.Next() {
		var r Run
		var ts int64
		if err := rows.Scan(&r.ID, &ts); err != nil {
			return nil, err
		}
		r.Started = time.UnixMilli(ts)
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (s *Store) Stats() (Stats, error) {
	var st Stats
	if err := s.Flush(); err != nil {
		return st, err
	}
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM operations),count(*),coalesce(sum(file_size),0) FROM screenshots WHERE status='saved'`).Scan(&st.Records, &st.Images, &st.ImageBytes)
	if err != nil {
		return st, err
	}
	for _, name := range []string{"activity.db", "activity.db-wal", "activity.db-shm"} {
		info, err := s.root.Stat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return st, err
		}
		st.DBBytes += info.Size()
	}
	return st, nil
}

// Keep database paths confined to files created by the history writer, even
// inside the history root (e.g. never accept the database as a screenshot).
var screenshotPath = regexp.MustCompile(`^screenshots/[0-9]{4}-[0-9]{2}-[0-9]{2}/[a-f0-9]{32}[.](jpg|png)$`)

func (s *Store) Frame(key int64, before bool) (Frame, error) {
	// Search outside the page filter; a hidden screenshot may be the closest one.
	// Select the nearest marker before checking availability, never a substitute.
	rel := `(o.id=a.id OR (o.id>a.id AND o.started_at>=a.ended_at)) ORDER BY o.id ASC`
	if before {
		rel = `o.id<a.id AND o.ended_at<=a.started_at ORDER BY o.id DESC`
	}
	var f Frame
	op := &f.Op
	var state, path string
	var start, end, size int64
	err := s.db.QueryRow(`SELECT o.sequence,o.session_key,o.started_at,o.ended_at,o.category,o.tool,o.title,
coalesce(i.status,'disabled'),coalesce(i.relative_path,''),coalesce(i.file_size,0),
coalesce(i.region_x,0),coalesce(i.region_y,0),coalesce(i.region_width,0),coalesce(i.region_height,0)
FROM operations a JOIN operations o ON o.run_id=a.run_id AND o.session_key=a.session_key
LEFT JOIN screenshots i ON i.operation_id=o.id
WHERE a.id=? AND o.category='截图' AND o.status='success'
AND NOT EXISTS (SELECT 1 FROM operations b WHERE b.run_id=a.run_id
 AND b.tool IN ('session_start','session_stop') AND b.id BETWEEN min(a.id,o.id) AND max(a.id,o.id))
AND `+rel+` LIMIT 1`, key).Scan(
		&op.ID, &op.Session, &start, &end, &op.Category, &op.Tool, &op.Title, &state, &path, &size,
		&op.Region.X, &op.Region.Y, &op.Region.Width, &op.Region.Height)
	if errors.Is(err, sql.ErrNoRows) {
		return Frame{Message: "此方向暂无关联截图"}, nil
	}
	if err != nil {
		return f, err
	}
	op.Started = time.UnixMilli(start)
	op.Ended = time.UnixMilli(end)
	if state != "saved" {
		f.Message = map[string]string{"disabled": "未启用历史截图保存", "skipped": "截图未保存", "missing": "截图文件不存在", "expired": "截图已过期，操作记录仍保留", "evicted": "截图已自动清理", "deleted": "截图已删除"}[state]
		if f.Message == "" {
			f.Message = "截图加载失败"
		}
		return f, nil
	}
	f.Message = "截图加载失败"
	if !screenshotPath.MatchString(path) || size <= 0 || size > 64<<20 {
		return f, nil
	}
	file, err := s.root.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		f.Message = "截图文件不存在"
		return f, nil
	}
	if err != nil {
		return f, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil {
		return f, err
	}
	if int64(len(data)) != size {
		return f, nil
	}
	op.Image = base64.StdEncoding.EncodeToString(data)
	f.Message = ""
	return f, nil
}
