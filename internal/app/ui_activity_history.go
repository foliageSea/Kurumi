//go:build windows

package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"kurumi/internal/history"
	"kurumi/internal/mcpserver"
)

const (
	scopeLive     = "本次运行"
	scopeDay      = "选择日期"
	scopeRun      = "运行批次"
	scopeAll      = "全部历史"
	dividerHeight = 24
)

var activityScopes = []string{scopeLive, "今天", "昨天", "最近 7 天", "最近 30 天", scopeDay, scopeRun, scopeAll}

// Requests are owned by the main thread. A different pointer invalidates a late
// completion (including after a clear, refresh or rapid change of selection).
type activityArchive struct {
	scope     string
	day       time.Time
	revision  uint64
	runs      *activityRuns
	run       string
	page      *activityPage
	frame     *activityFrame
	frameBusy bool
	due       time.Time
	confirm   historyConfirmation
}
type activityRuns struct {
	names   []string
	ids     map[string]string
	loading bool
	message string
}
type activityPage struct {
	filter  history.Filter
	data    history.Page
	ops     []mcpserver.Operation
	loading bool
	message string
}
type activityFrame struct {
	key    int64
	before bool
	frame  history.Frame
}

func (s *timelineState) archived() bool { return s.archive.scope != "" && s.archive.scope != scopeLive }

func (s *timelineState) resetPage() {
	s.selectStep(0)
	s.frameID = 0
	s.bitmap = nil
	s.archive.page = nil
	s.archive.frame = nil
	s.archive.due = time.Time{}
}

func (s *timelineState) changeFilter(c *ui.Context) {
	s.resetPage()
	if s.archived() {
		s.archive.due = time.Now().Add(200 * time.Millisecond)
		c.After(200 * time.Millisecond)
	}
}

func (s *timelineState) resumeLive() {
	s.archive.scope = scopeLive
	s.query = ""
	s.filter = ""
	s.resetPage()
}

// Day bounds are local calendar midnights, not fixed 24-hour offsets.
func (h *activityArchive) bounds() (history.Filter, bool) {
	d := h.day.Local()
	start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	switch h.scope {
	case scopeAll:
		return history.Filter{}, true
	case scopeRun:
		if h.runs == nil || h.runs.ids[h.run] == "" {
			return history.Filter{}, false
		}
		return history.Filter{RunID: h.runs.ids[h.run]}, true
	case "昨天":
		end = start
		start = start.AddDate(0, 0, -1)
	case "最近 7 天":
		start = start.AddDate(0, 0, -6)
	case "最近 30 天":
		start = start.AddDate(0, 0, -29)
	case "今天", scopeDay:
	default:
		return history.Filter{}, false
	}
	return history.Filter{From: start.UnixMilli(), To: end.UnixMilli()}, true
}

func (a *App) requestRuns() {
	h := &a.timeline.archive
	pending := &activityRuns{loading: true}
	h.runs = pending
	store := a.history
	go func() {
		runs, err := store.Runs()
		r := activityRuns{ids: make(map[string]string)}
		if err != nil {
			r.message = "批次读取失败"
		} else if len(runs) == 0 {
			r.message = "暂无运行批次"
		}
		for i, v := range runs {
			name := fmt.Sprintf("%s · %d", v.Started.Local().Format("06-01-02 15:04"), len(runs)-i)
			r.names = append(r.names, name)
			r.ids[name] = v.ID
		}
		a.onMain(func() {
			if h.runs != pending {
				return
			}
			h.runs = &r
			if len(r.names) > 0 {
				h.run = r.names[0]
			}
			a.invalidate()
		})
	}()
}

func (a *App) requestPage(f history.Filter) {
	s := &a.timeline
	s.resetPage()
	pending := &activityPage{filter: f, loading: true}
	s.archive.page = pending
	store := a.history
	go func() {
		data, err := store.Query(f)
		page := activityPage{filter: f}
		if err != nil {
			page.message = "历史记录加载失败，请刷新重试"
		} else {
			page.setRows(data)
		}
		a.onMain(func() {
			if s.archive.page != pending {
				return
			}
			s.archive.page = &page
			a.invalidate()
		})
	}()
}

func (p *activityPage) setRows(data history.Page) {
	p.data = data
	p.ops = make([]mcpserver.Operation, len(data.Rows))
	for i, row := range data.Rows {
		// Use unique keys for playback and widget state; keep the original sequence for display.
		p.ops[i] = row.Operation
		p.ops[i].ID = uint64(row.Key)
	}
}

func (a *App) archiveFrame(key int64) history.Frame {
	s := &a.timeline
	h := &s.archive
	if h.frame != nil && h.frame.key == key && h.frame.before == s.before {
		return h.frame.frame
	}
	// Scrubbing the slider must not queue hundreds of image reads. Once the
	// current read finishes, the next frame requests only the latest selection.
	if h.frameBusy {
		return history.Frame{Message: "正在加载截图…"}
	}
	h.frameBusy = true
	pending := &activityFrame{key: key, before: s.before, frame: history.Frame{Message: "正在加载截图…"}}
	h.frame = pending
	s.bitmap = nil
	s.frameID = 0
	store := a.history
	go func() {
		frame, err := store.Frame(key, pending.before)
		if err != nil {
			frame = history.Frame{Message: "截图加载失败"}
		}
		a.onMain(func() {
			h.frameBusy = false
			if h.frame == pending {
				pending.frame = frame
			}
			a.invalidate()
		})
	}()
	return pending.frame
}

func (a *App) historyToolbar(c *ui.Context, t *ui.Theme, p palette) []mcpserver.Operation {
	s := &a.timeline
	h := &s.archive
	if h.scope == "" {
		h.scope = scopeLive
	}
	if h.revision != a.historyRevision {
		h.revision = a.historyRevision
		h.runs = nil
		h.confirm = historyConfirmation{}
		s.resetPage()
	}
	var ops []mcpserver.Operation
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
		ui.Text(c, "操作时间线").Bold().FontSize(16)
		if ui.Select(c.Key("activity-scope"), &h.scope, activityScopes).Width(124).Label("时间范围").Disabled(a.history == nil).Changed() {
			h.day = time.Now()
			h.runs = nil
			s.resetPage()
		}
		if h.scope == scopeDay {
			if ui.DateInput(c.Key("activity-day"), &h.day).Label("历史日期").Width(136).Changed() {
				s.resetPage()
			}
		}
		if h.scope == scopeRun && a.history != nil {
			if h.runs == nil {
				a.requestRuns()
			}
			if len(h.runs.names) > 0 {
				if ui.Select(c.Key("activity-run"), &h.run, h.runs.names).Label("选择运行批次").Width(180).Changed() {
					s.resetPage()
				}
			} else if !h.runs.loading {
				ui.Text(c, h.runs.message).FontSize(12)
			}
		}
		total, failed, running := 0, 0, 0
		if s.archived() {
			if f, ok := h.bounds(); ok && h.page == nil && a.history != nil {
				if time.Now().Before(h.due) {
					c.After(time.Until(h.due))
				} else {
					f.Query = strings.TrimSpace(s.query)
					f.Category = s.filter
					a.requestPage(f)
				}
			}
			if pg := h.page; pg != nil {
				ops = pg.ops
				total = pg.data.Total
				failed = pg.data.Failed
				running = pg.data.Running
			}
		} else if a.mcpSrv != nil {
			ops = a.mcpSrv.Operations()
			total = len(ops)
			for _, op := range ops {
				if op.Failure != "" {
					failed++
				}
				if op.Ended.IsZero() {
					running++
				}
			}
			if running > 0 {
				c.After(time.Second)
			}
		}
		counts := fmt.Sprintf("共 %d · 成功 %d · 失败 %d · 执行中 %d", total, total-failed-running, failed, running)
		if h.scope == scopeRun || h.scope == scopeDay {
			counts = fmt.Sprintf("共 %d · 失败 %d · 执行中 %d", total, failed, running)
		}
		telemetryChip(c, p, t, counts)
		ui.Spacer(c)
		if s.archived() {
			if timelineButton(c.Key("activity-refresh"), "刷新历史", iconRefresh, false) {
				if h.scope != scopeDay {
					h.day = time.Now()
				}
				if h.scope == scopeRun && (h.runs == nil || len(h.runs.names) == 0) {
					h.runs = nil
				}
				s.resetPage()
				ops = nil
			}
		} else {
			ui.Text(c, a.historyStatus()).FontSize(11).SingleLine().TextColor(t.TextMuted).Tooltip("实时视图保留最近 300 条；选择时间范围查看已保存记录")
		}
		if timelineButton(c.Key("activity-settings"), "操作记录设置", iconSettings, false) {
			a.openSettings(settingsTabHistory)
		}
		if ui.Button(c.Key("history-clear"), "清空记录").Disabled(total == 0).Clicked() {
			s.next = time.Time{}
			a.askActivityClear()
		}
	})
	return ops
}

func (a *App) askActivityClear() {
	s := &a.timeline
	h := &s.archive
	scope := h.scope
	var f history.Filter
	if s.archived() {
		var ok bool
		f, ok = h.bounds()
		if !ok {
			return
		}
		switch h.scope {
		case scopeDay:
			scope = h.day.Format(time.DateOnly)
		case scopeRun:
			scope = h.run
		case "今天", "昨天", "最近 7 天", "最近 30 天":
			scope = time.UnixMilli(f.From).Local().Format(time.DateOnly)
			if end := time.UnixMilli(f.To - 1).Local().Format(time.DateOnly); end != scope {
				scope += " 至 " + end
			}
		}
	} else if a.history != nil {
		f.RunID = a.history.RunID()
		if f.RunID == "" {
			return
		} // never turn a current-run clear into all history
	}
	h.confirm.ask("清空「"+scope+"」？", "将删除该范围内所有操作和关联截图，不限当前筛选或分页。此操作无法撤销。", "确认清空", func() {
		a.clearHistory(f, false)
		s.resumeLive()
	})
}

func (s *timelineState) pageControls(c *ui.Context, a *App, t *ui.Theme) {
	pg := s.archive.page
	if pg == nil || len(pg.ops) == 0 {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		if ui.Button(c.Key("activity-older"), "较早").Disabled(!pg.data.Older).Clicked() {
			f := pg.filter
			f.Before = pg.data.Rows[0].Key
			f.After = 0
			a.requestPage(f)
		}
		ui.Spacer(c)
		ui.Textf(c, "本页 %d 条", len(pg.ops)).TextColor(t.TextMuted).FontSize(11)
		ui.Spacer(c)
		if ui.Button(c.Key("activity-newer"), "较新").Disabled(!pg.data.Newer).Clicked() {
			f := pg.filter
			f.Before = 0
			f.After = pg.data.Rows[len(pg.ops)-1].Key
			a.requestPage(f)
		}
	})
}

func (s *timelineState) divider(i int) bool {
	if !s.archived() {
		return false
	}
	rows := s.archive.page.data.Rows
	return i == 0 || rows[i].RunID != rows[i-1].RunID || rows[i].Started.Local().Format(time.DateOnly) != rows[i-1].Started.Local().Format(time.DateOnly)
}

func (s *timelineState) scrollTo(pos int) {
	offset := max(0, (pos-3)*timelineRowHeight)
	if s.archived() {
		for i := 0; i <= pos; i++ {
			if s.divider(i) {
				offset += dividerHeight
			}
		}
	}
	s.scroll.Y = float32(offset)
}
