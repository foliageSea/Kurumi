//go:build windows

package agentctrl

import (
	"encoding/json"
	"fmt"
	"time"

	"golang.org/x/sys/windows"

	"kurumi/internal/inputbridge"
)

// RunAgent connects to the host KurumiControl named pipe and executes incoming
// screen/input/window/clipboard/launch requests inside the Windows child session.
func RunAgent(pipeName string, onlyChildSession bool) error {
	if pipeName == "" {
		pipeName = PipeName
	}
	if onlyChildSession && !inputbridge.IsRunningInChildSession() {
		return nil
	}

	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return err
	}

	for {
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err != nil {
			time.Sleep(1 * time.Second)
			continue
		}

		serveAgentPipe(h)
		_ = windows.CloseHandle(h)
		time.Sleep(300 * time.Millisecond)
	}
}

func serveAgentPipe(h windows.Handle) {
	rw := pipeRW{h: h}
	for {
		reqBytes, err := ReadFrame(rw)
		if err != nil {
			return
		}
		var req Request
		if err := json.Unmarshal(reqBytes, &req); err != nil {
			respBytes, _ := json.Marshal(Response{Error: fmt.Sprintf("请求解析失败: %v", err)})
			if WriteFrame(rw, respBytes) != nil {
				return
			}
			continue
		}

		res, callErr := dispatchRequest(req)
		resp := Response{ID: req.ID}
		if callErr != nil {
			resp.Error = callErr.Error()
		} else if res != nil {
			b, err := json.Marshal(res)
			if err != nil {
				resp.Error = fmt.Sprintf("结果编码失败: %v", err)
			} else {
				resp.Result = b
			}
		}

		respBytes, err := json.Marshal(resp)
		if err != nil {
			return
		}
		if err := WriteFrame(rw, respBytes); err != nil {
			return
		}
	}
}

func dispatchRequest(req Request) (any, error) {
	switch req.Method {
	case MethodPing:
		return map[string]any{"ok": true}, nil

	case MethodScreenCapture:
		var p ScreenCaptureParams
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				return nil, fmt.Errorf("参数错误: %w", err)
			}
		}
		return captureScreen(p)

	case MethodMouseMove:
		var p MouseMoveParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleMouseMove(p)

	case MethodMouseClick:
		var p MouseClickParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleMouseClick(p)

	case MethodMouseDrag:
		var p MouseDragParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleMouseDrag(p)

	case MethodMouseScroll:
		var p MouseScrollParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleMouseScroll(p)

	case MethodKeyboardType:
		var p KeyboardTypeParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleKeyboardType(p)

	case MethodKeyboardKey:
		var p KeyboardHotkeyParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleKeyboardHotkey(p)

	case MethodWindowList:
		return handleWindowList()

	case MethodWindowFocus:
		var p WindowFocusParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleWindowFocus(p)

	case MethodClipboardGet:
		return handleClipboardGet()

	case MethodClipboardSet:
		var p ClipboardSetParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return map[string]any{"ok": true}, handleClipboardSet(p)

	case MethodAppLaunch:
		var p AppLaunchParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, fmt.Errorf("参数错误: %w", err)
		}
		return handleAppLaunch(p)

	default:
		return nil, fmt.Errorf("未知控制命令: %s", req.Method)
	}
}
