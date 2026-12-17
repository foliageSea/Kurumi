//go:build windows

package app

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"kurumi/internal/mcpserver"
)

const timelineRowHeight = 56

type timelineState struct {
	archive           activityArchive
	query, filter     string
	lastFollowed      uint64
	selected, frameID uint64 // zero selection follows the newest matching operation
	scroll            ui.ScrollState
	before            bool
	bitmap            *ui.Bitmap
	next              time.Time
	speed             int
}

func (s *timelineState) selectStep(id uint64) {
	s.lastFollowed = 0
	s.selected = id
	s.next = time.Time{}
	s.before = false
}

func (s *timelineState) matches(ops []mcpserver.Operation) ([]int, int) {
	q := strings.ToLower(strings.TrimSpace(s.query))
	var rows []int
	pos := -1
	for i, v := range ops {
		if !s.archived() && s.filter != "" && s.filter != v.Category && !(s.filter == "异常" && v.Failure != "") {
			continue
		}
		if !s.archived() && q != "" && !strings.Contains(strings.ToLower(v.Title+" "+v.Tool+" "+v.Summary+" "+v.Failure), q) {
			continue
		}
		if s.selected == v.ID {
			pos = len(rows)
		}
		rows = append(rows, i)
	}
	if pos < 0 && s.selected != 0 {
		s.selectStep(0)
	}
	if pos < 0 {
		pos = len(rows) - 1
	}
	return rows, pos
}

func status(op mcpserver.Operation, t *ui.Theme) (string, ui.Color) {
	if op.Failure == "INTERRUPTED" {
		return "已中断", t.Warning
	}
	if op.Ended.IsZero() {
		return "执行中", t.Warning
	}
	if op.Failure != "" {
		return "失败", t.Danger
	}
	return "成功", t.Success
}

func elapsed(op mcpserver.Operation) string {
	if op.Failure == "INTERRUPTED" {
		return "—"
	}
	if op.Ended.IsZero() {
		return "…"
	}
	d := op.Ended.Sub(op.Started)
	if d < time.Millisecond {
		return "<1ms"
	}
	return d.Round(time.Millisecond).String()
}

func (a *App) viewActivity(c *ui.Context, t *ui.Theme, p palette) {
	s := &a.timeline
	ui.Column(c).Fill().Padding(14, 18).Gap(10).Children(func() {
		ops := a.historyToolbar(c, t, p)
		ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
			ui.Column(c).Width(360).FillHeight().Padding(10).Gap(8).Radius(12).Background(p.card).Border(1, p.border).Clip().Children(func() {
				if ui.TextInput(c.Key("op-query"), &s.query).Label("搜索操作").Placeholder("搜索操作、工具名或错误码").FillWidth().Changed() {
					s.changeFilter(c)
					if s.archived() {
						ops = nil
					}
				}
				ui.Row(c).Gap(2).Children(func() {
					for _, name := range []string{"全部", "会话", "桌面", "窗口", "浏览器", "截图", "异常"} {
						key := name
						if name == "全部" {
							key = ""
						}
						b := ui.ButtonBase(c.Key("op-"+name)).Padding(5, 7).Radius(6).Cursor(ui.CursorPointer)
						if s.filter == key {
							b.Background(t.Accent.Alpha(.13)).TextColor(p.accentInk)
						} else if b.Hovered() {
							b.Background(p.pillBg)
						}
						if b.Children(func() { ui.Text(c, name).FontSize(12).SingleLine() }).Clicked() {
							s.filter = key
							s.resetPage()
							if s.archived() {
								ops = nil
							}
						}
					}
				})
				rows, pos := s.matches(ops)
				if pos < 0 {
					ui.Column(c).Grow(1).FillWidth().Center().Children(func() {
						msg := "没有匹配的操作"
						if s.archived() {
							if pg := s.archive.page; pg == nil || pg.loading {
								msg = "正在读取历史记录…"
								if s.archive.scope == scopeRun && s.archive.runs != nil && s.archive.runs.message != "" {
									msg = s.archive.runs.message
								}
							} else if pg.message != "" {
								msg = pg.message
							}
						} else if len(ops) == 0 {
							msg = "等待 Agent 调用 Kurumi MCP"
						}
						ui.Text(c, msg).TextColor(t.TextMuted)
					})
					return
				}
				if !s.next.IsZero() {
					if !time.Now().Before(s.next) {
						pos = min(pos+1, len(rows)-1)
						s.selected = ops[rows[pos]].ID
						s.next = time.Now().Add(s.interval())
						s.scrollTo(pos)
					}
					if pos == len(rows)-1 {
						s.next = time.Time{}
					} else {
						c.After(time.Until(s.next))
					}
				}
				if s.selected == 0 && s.lastFollowed != ops[rows[pos]].ID {
					s.lastFollowed = ops[rows[pos]].ID
					s.scroll.Y = math.MaxFloat32
				}
				// Leave a gutter for the overlay scrollbar, including its hover width.
				ui.Scroll(c).TrackScroll(&s.scroll).Grow(1).PaddingRight(16).Children(func() {
					for j, i := range rows {
						op := ops[i]
						if s.divider(i) {
							run := s.archive.page.data.Rows[i].RunID
							ui.Row(c).Height(dividerHeight).AlignItems(ui.Center).Gap(8).Children(func() {
								ui.Textf(c, "%s  ·  批次 %.8s", op.Started.Local().Format(time.DateOnly), run).FontSize(11).TextColor(t.TextMuted).Tooltip(run)
								ui.Box(c).Height(1).Grow(1).Background(p.border)
							})
						}
						label, color := status(op, t)
						b := ui.ButtonBase(c.Key(fmt.Sprintf("event-%d", op.ID))).FillWidth().Height(timelineRowHeight).Padding(0, 8).Radius(7).AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer)
						if j == pos {
							b.Background(t.Accent.Alpha(.11))
						} else if b.Hovered() {
							b.Background(p.cardHover)
						}
						if b.Children(func() {
							ui.Text(c, op.Started.Local().Format("15:04:05")).FontSize(11).Width(53).TextColor(t.TextMuted)
							// Each half-line reaches the row edge; omit the two outer tails.
							ui.Column(c).AlignItems(ui.Center).Children(func() {
								const halfLine = (timelineRowHeight - 8) / 2
								top := ui.Box(c).Width(1).Height(halfLine)
								if j > 0 && !s.divider(i) {
									top.Background(p.border)
								}
								ui.Box(c).Size(8, 8).Radius(4).Background(color)
								bottom := ui.Box(c).Width(1).Height(halfLine)
								if j+1 < len(rows) && !s.divider(rows[j+1]) {
									bottom.Background(p.border)
								}
							})
							ui.Column(c).Grow(1).Gap(3).Children(func() {
								ui.Text(c, op.Title).FontSize(13).Bold().SingleLine()
								desc := op.Summary
								if desc == "" {
									desc = op.Tool
								}
								ui.Text(c, desc).FontSize(11).TextColor(t.TextMuted).SingleLine()
							})
							ui.Text(c, elapsed(op)).FontSize(11).TextColor(t.TextMuted).SingleLine()
							ui.Text(c, label).TextColor(color).FontSize(11).SingleLine()
						}).Clicked() {
							s.selectStep(op.ID)
						}
					}
				})
				if s.archived() {
					s.pageControls(c, a, t)
					if s.archive.page == nil {
						ops = nil
					}
				}
			})
			ui.Column(c).Grow(1).FillHeight().Background(p.card).Radius(12).Border(1, p.border).Padding(14).Gap(10).Children(func() {
				rows, pos := s.matches(ops)
				if pos < 0 {
					s.bitmap = nil
					s.frameID = 0
					ui.Column(c).Fill().Center().Gap(8).Children(func() {
						ui.Icon(c, iconBot).FontSize(30).TextColor(t.TextMuted)
						ui.Text(c, "选择一条操作查看现场").TextColor(t.TextMuted)
					})
					return
				}
				s.detail(c, t, p, ops, rows, pos, a)
			})
		})
	})
	s.archive.confirm.show(c.Key("activity-clear-modal"))
}

func (s *timelineState) interval() time.Duration { return time.Second * 3 / (2 << s.speed) }

func (s *timelineState) detail(c *ui.Context, t *ui.Theme, p palette, ops []mcpserver.Operation, rows []int, pos int, a *App) {
	index := rows[pos]
	op := ops[index]
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "操作现场").Bold().FontSize(15)
		ui.Spacer(c)
		for i, label := range []string{"操作前", "操作后"} {
			b := ui.ButtonBase(c.Key("frame-"+label)).Padding(5, 10).Radius(6).Cursor(ui.CursorPointer)
			if s.before == (i == 0) {
				b.Background(p.pillBg).TextColor(p.accentInk)
			}
			if b.Children(func() { ui.Text(c, label).FontSize(12) }).Clicked() {
				s.before = i == 0
				s.next = time.Time{}
			}
		}
	})
	seq := op.ID
	var frame mcpserver.Operation
	var frameMessage string
	if s.archived() {
		seq = s.archive.page.data.Rows[index].ID
		result := a.archiveFrame(int64(op.ID))
		frame = result.Op
		frameMessage = result.Message
	} else {
		frame = mcpserver.NearbyFrame(ops, index, s.before)
	}
	if s.frameID != frame.ID || frame.Image == "" {
		s.frameID = frame.ID
		s.bitmap = nil
		if frame.Image != "" {
			if buf, err := base64.StdEncoding.DecodeString(frame.Image); err == nil {
				s.bitmap, _ = ui.DecodeBitmapScaled(buf, 960)
			}
		}
	}
	ui.Column(c).FillWidth().Height(225).Radius(8).Background(p.cardInset).Clip().Center().Children(func() {
		if s.bitmap != nil {
			ui.Box(c).Size(440, 225).Clip().Children(func() {
				ui.Image(c, s.bitmap).Size(440, 225).Fit(ui.Contain)
				if op.Click == nil || op.Failure != "" {
					return
				}
				w, h := s.bitmap.Size()
				region := frame.Region
				x, y := op.Click[0]-region.X, op.Click[1]-region.Y
				if x < 0 || y < 0 || x >= region.Width || y >= region.Height {
					return
				}
				scale := min(440/float32(w), 225/float32(h))
				left := (440-float32(w)*scale)/2 + float32(x)*float32(w)*scale/float32(region.Width)
				top := (225-float32(h)*scale)/2 + float32(y)*float32(h)*scale/float32(region.Height)
				ui.Box(c).Absolute().Left(left-8).Top(top-8).Size(16, 16).Radius(8).Border(2, ui.Hex("#FF4433")).Background(brandFlare.Alpha(.35))
			})
			return
		}
		msg := "此方向暂无关联截图"
		if frame.ID != 0 {
			msg = "截图已释放或无法显示"
			if frame.Summary != "" && frame.Image == "" {
				msg = frame.Summary
			}
		}
		if frameMessage != "" {
			msg = frameMessage
		} else if frame.Image != "" {
			msg = "截图加载失败"
		}
		ui.Text(c, msg).FontSize(13).TextColor(t.TextMuted)
	})
	caption := "仅展示 MCP 返回的截图，不会自动截屏"
	if frame.ID != 0 {
		caption = fmt.Sprintf("相邻截图  #%d  ·  %s   /   非实时画面", frame.ID, frame.Started.Local().Format("01-02 15:04:05.000"))
	}
	ui.Text(c, caption).FontSize(11).TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		move := func(j int) { s.selectStep(ops[rows[j]].ID); s.scrollTo(j) }
		if timelineButton(c.Key("prev-op"), "上一步", iconPreviousStep, pos == 0) {
			move(pos - 1)
		}
		play, glyph := "回放", iconPlay
		if !s.next.IsZero() {
			play, glyph = "暂停", iconPause
		}
		if timelineButton(c.Key("play-op"), play, glyph, len(rows) < 2) {
			if !s.next.IsZero() {
				s.next = time.Time{}
			} else {
				if pos == len(rows)-1 {
					move(0)
				}
				s.before = false
				s.next = time.Now().Add(s.interval())
				c.After(s.interval())
			}
		}
		if timelineButton(c.Key("next-op"), "下一步", iconNextStep, pos == len(rows)-1) {
			move(pos + 1)
		}
		value := float64(pos)
		if ui.Slider(c.Key("op-position"), &value, 0, float64(max(1, len(rows)-1))).Step(1).Grow(1).Disabled(len(rows) < 2).Changed() {
			move(min(int(value), len(rows)-1))
		}
		ui.Textf(c, "%d/%d", pos+1, len(rows)).FontSize(11).SingleLine()
		if ui.Button(c.Key("op-speed"), []string{"1×", "2×", "4×"}[s.speed]).Clicked() {
			s.speed = (s.speed + 1) % 3
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(p.border)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		label, color := status(op, t)
		ui.Text(c, op.Title).Bold().FontSize(14)
		ui.Text(c, label).TextColor(color).FontSize(12)
		ui.Spacer(c)
		follow := "跟随最新"
		if !s.archived() && s.selected == 0 {
			follow = "跟随中"
		}
		if timelineButton(c.Key("follow-op"), follow, iconFollowLatest, !s.archived() && s.selected == 0) {
			if s.archived() {
				s.resumeLive()
			} else {
				s.selectStep(0)
			}
		}
	})
	ui.Textf(c, "#%d   ·   %s   ·   %s   ·   %s", seq, op.Tool, op.Started.Local().Format("15:04:05.000"), elapsed(op)).FontSize(12).TextColor(t.TextMuted).SingleLine()
	desc := op.Summary
	if op.Failure != "" {
		desc = "错误码：" + op.Failure
	} else if desc == "" {
		desc = op.Category + "操作"
	}
	ui.Text(c, desc).FontSize(12).SingleLine()
}

func timelineButton(c *ui.Context, label string, glyph *ui.SVG, disabled bool) bool {
	return ui.Button(c, "").Label(label).Tooltip(label).Disabled(disabled).Size(32, 32).Padding(0).Center().Children(func() {
		ui.Icon(c, glyph).FontSize(16)
	}).Clicked()
}
