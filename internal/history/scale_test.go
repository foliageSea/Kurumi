package history

import (
	"testing"
	"time"
)

// Exercise a large archive independently of the producer queue and its backpressure.
func BenchmarkArchive100k(b *testing.B) {
	s, err := Open(b.TempDir(), "bench", Options{Enabled: true, MaxRows: 200000})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	if err := s.Flush(); err != nil {
		b.Fatal(err)
	}
	_, err = s.db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<100000)
INSERT INTO operations(run_id,session_key,sequence,started_at,ended_at,category,tool,title,summary,status)
SELECT ?,'1',n,?+n,?+n+1,'桌面','mouse_click','鼠标点击','左键 (10, 20)','success' FROM seq`, s.RunID(), time.Now().UnixMilli(), time.Now().UnixMilli())
	if err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{"", "mouse_click"} {
		b.Run("query_"+q, func(b *testing.B) {
			for b.Loop() {
				p, err := s.Query(Filter{Query: q})
				if err != nil || p.Total != 100000 || len(p.Rows) != 100 || p.Rows[0].ID != 99901 {
					b.Fatalf("query: total %d rows %d err %v", p.Total, len(p.Rows), err)
				}
			}
		})
	}
}
