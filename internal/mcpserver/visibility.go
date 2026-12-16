package mcpserver

import (
	"context"
	"kurumi/internal/agentctrl"
	"time"
)

type focusSnapshot struct {
	session, pid uint32
	hwnd         uint64
}

func activeWindow(wins []agentctrl.WindowInfo) agentctrl.WindowInfo {
	for _, w := range wins {
		if w.Focused {
			return w
		}
	}
	return agentctrl.WindowInfo{}
}

func (s *Server) setVisibility(ctx context.Context, visible bool) callToolResult {
	if !s.desktopMu.TryLock() {
		return errorToolResult("另一项窗口操作正在进行，请稍后再试")
	}
	defer s.desktopMu.Unlock()
	st, err := s.backend.SessionStatus(ctx)
	saved := s.hiddenFocus
	if err != nil || st.ChildSessionID == 0 || saved.session != st.ChildSessionID {
		saved = focusSnapshot{}
	}
	if err == nil && st.ControlAgentOnline && st.ChildSessionID != 0 {
		// Prefer a target selected while hidden over the stale hide-time target.
		if wins, e := s.windows(ctx); e == nil {
			w := activeWindow(wins)
			if w.HWND != 0 {
				saved = focusSnapshot{st.ChildSessionID, w.PID, w.HWND}
			}
		}
	}
	if err := s.backend.SetSessionVisibility(ctx, visible); err != nil {
		return errorToolResult(err.Error())
	}
	s.hiddenFocus = saved
	result := map[string]any{"ok": true, "visible": visible, "focus_verified": false}
	if visible {
		s.hiddenFocus = focusSnapshot{}
		select {
		case <-ctx.Done():
			return jsonTextResult(result)
		case <-time.After(100 * time.Millisecond):
		}
	}
	wins, err := s.windows(ctx)
	if err != nil {
		result["focus_error"] = err.Error()
		return jsonTextResult(result)
	}
	actual := activeWindow(wins)
	if visible && actual.HWND == 0 && saved.hwnd != 0 && !s.IsPaused() {
		for _, w := range wins {
			if w.HWND != saved.hwnd || w.PID != saved.pid || w.Minimized {
				continue
			}
			if err := s.backend.CallAgent(ctx, agentctrl.MethodWindowFocus, agentctrl.WindowFocusParams{HWND: w.HWND}, nil); err != nil {
				result["focus_error"] = err.Error()
			}
			wins, err = s.windows(ctx)
			if err != nil {
				result["focus_error"] = err.Error()
				return jsonTextResult(result)
			}
			actual = activeWindow(wins)
			break
		}
	}
	result["focused_hwnd"] = actual.HWND
	result["focus_verified"] = actual.HWND != 0
	if visible && saved.hwnd != 0 {
		result["focus_restored"] = actual.HWND == saved.hwnd && actual.PID == saved.pid
	}
	return jsonTextResult(result)
}
