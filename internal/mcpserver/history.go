package mcpserver

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	HistoryLimit = 300
	imageBudget  = 24 << 20 // encoded bytes, shared with existing MCP responses
)

// Operation contains only display-safe metadata. Never retain raw tool arguments,
// output text, URLs, window titles, clipboard contents or error messages.
type Operation struct {
	ID                                      uint64
	Session                                 string // connection generation within this run
	Started, Ended                          time.Time
	Tool, Title, Category, Summary, Failure string
	Image                                   string // existing MCP screenshot; local memory only
	Click                                   *[2]int
	Region                                  struct{ X, Y, Width, Height int } `json:"actual_region"`
}

var labels = map[string][2]string{
	"session_status":         {"检查会话", "会话"},
	"session_start":          {"启动会话", "会话"},
	"session_stop":           {"停止会话", "会话"},
	"session_set_visibility": {"切换可见性", "会话"},
	"mouse_move":             {"移动鼠标", "桌面"},
	"mouse_click":            {"鼠标点击", "桌面"},
	"mouse_drag":             {"拖动鼠标", "桌面"},
	"mouse_scroll":           {"滚动鼠标", "桌面"},
	"keyboard_type":          {"键盘输入", "桌面"},
	"keyboard_hotkey":        {"快捷键", "桌面"},
	"clipboard_get":          {"读取剪贴板", "桌面"},
	"clipboard_set":          {"写入剪贴板", "桌面"},
	"process_list":           {"查询进程", "窗口"},
	"process_kill":           {"结束进程", "窗口"},
	"window_list":            {"列出窗口", "窗口"},
	"window_focus":           {"聚焦窗口", "窗口"},
	"window_wait":            {"等待窗口", "窗口"},
	"app_open":               {"打开应用", "窗口"},
	"app_launch":             {"启动应用", "窗口"},
	"browser_open":           {"打开浏览器", "浏览器"},
	"browser_navigate":       {"网页跳转", "浏览器"},
	"desktop_inspect":        {"检查桌面", "截图"},
	"screen_capture":         {"屏幕截图", "截图"},
}

func summary(p callToolParams, op *Operation) string {
	switch p.Name {
	case "mouse_click", "mouse_move", "mouse_scroll":
		var v struct {
			X, Y   *int
			Button string
		}
		if json.Unmarshal(p.Arguments, &v) == nil && v.X != nil && v.Y != nil {
			label := ""
			if p.Name == "mouse_click" {
				op.Click = &[2]int{*v.X, *v.Y}
				label = map[string]string{"": "左键 ", "left": "左键 ", "right": "右键 ", "middle": "中键 "}[v.Button]
			}
			return fmt.Sprintf("%s(%d, %d)", label, *v.X, *v.Y)
		}
	case "keyboard_type", "keyboard_hotkey", "clipboard_get", "clipboard_set":
		return "内容已隐藏"
	case "browser_open", "browser_navigate":
		return "网址已隐藏"
	}
	return ""
}

// ObserveOperations receives immutable snapshots under mu; the callback must
// enqueue only, never wait for disk or reenter the server.
func (s *Server) ObserveOperations(fn func(Operation)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observer = fn
}

func (s *Server) NewDesktopEpoch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionEpoch++
}

// Called with s.mu held. IDs never reset on clear, even for overlapping calls.
func (s *Server) beginOperation(id uint64, p callToolParams) {
	label, ok := labels[p.Name]
	if !ok {
		p.Name = "unknown"
		label = [2]string{"未知工具", "其他"}
	}
	if len(s.history) == HistoryLimit {
		copy(s.history, s.history[1:])
		s.history = s.history[:HistoryLimit-1]
	}
	op := Operation{ID: id, Started: s.lastCallAt, Tool: p.Name, Title: label[0], Category: label[1]}
	op.Summary = summary(p, &op)
	op.Session = fmt.Sprint(s.sessionEpoch)
	s.history = append(s.history, op)
	if s.pending == nil {
		s.pending = make(map[uint64]Operation)
	}
	s.pending[id] = op
	if s.observer != nil {
		s.observer(op)
	}
}

func (s *Server) finishOperation(id uint64, res callToolResult) {
	op, ok := s.pending[id]
	if !ok {
		return
	}
	delete(s.pending, id)
	op.Ended = time.Now()
	if res.IsError {
		op.Failure = "TOOL_ERROR"
		if res.StructuredContent != nil && res.StructuredContent.Code != "" {
			op.Failure = res.StructuredContent.Code
		}
	} else if op.Category == "截图" {
		for _, item := range res.Content {
			if item.Type == "image" {
				op.Image = item.Data
			} else if item.Type == "text" {
				var meta struct {
					Region struct{ X, Y, Width, Height int } `json:"actual_region"`
				}
				if json.Unmarshal([]byte(item.Text), &meta) == nil {
					op.Region = meta.Region
				}
			}
		}
	}
	if s.observer != nil {
		s.observer(op)
	}
	for i := len(s.history) - 1; i >= 0; i-- {
		if s.history[i].ID != id {
			continue
		}
		s.history[i] = op
		if op.Image == "" {
			return
		}
		free := imageBudget
		for j := len(s.history) - 1; j >= 0; j-- {
			v := &s.history[j]
			if len(v.Image) > free {
				v.Image = ""
				v.Summary = "截图已释放"
			} else {
				free -= len(v.Image)
			}
		}
		return
	}
}

func (s *Server) Operations() []Operation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Operation(nil), s.history...)
}

func (s *Server) ClearOperations() { s.ClearRange(0, 0, false, nil) }

// ClearRange atomically orders a nonblocking storage barrier with live updates.
// Preserve calls started after the barrier and discard late completions of cleared calls.
func (s *Server) ClearRange(from, to int64, imagesOnly bool, enqueue func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enqueue != nil && !enqueue() {
		return
	}
	matches := func(op Operation) bool {
		ms := op.Started.UnixMilli()
		return (from == 0 || ms >= from) && (to == 0 || ms < to)
	}
	if !imagesOnly {
		for id, op := range s.pending {
			if matches(op) {
				delete(s.pending, id)
			}
		}
	}
	keep := s.history[:0]
	for _, op := range s.history {
		if matches(op) {
			if !imagesOnly {
				continue
			}
			if op.Image != "" {
				op.Image = ""
				op.Summary = "截图已删除"
			}
		}
		keep = append(keep, op)
	}
	clear(s.history[len(keep):])
	s.history = keep
}

// NearbyFrame never substitutes a more distant image for an evicted one.
func NearbyFrame(ops []Operation, index int, before bool) Operation {
	if index < 0 || index >= len(ops) {
		return Operation{}
	}
	target := ops[index]
	step := 1
	if before {
		step = -1
		index--
	}
	for ; index >= 0 && index < len(ops); index += step {
		op := ops[index]
		if op.Session != target.Session || op.Tool == "session_start" || op.Tool == "session_stop" {
			break
		}
		if before && op.Ended.After(target.Started) || !before && op.ID != target.ID && (target.Ended.IsZero() || op.Started.Before(target.Ended)) {
			continue
		}
		if op.Category == "截图" && op.Failure == "" && !op.Ended.IsZero() {
			return op
		}
	}
	return Operation{}
}
