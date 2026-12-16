package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"kurumi/internal/agentctrl"
)

func captureSchema() map[string]any {
	return objSchema(map[string]any{
		"format":    map[string]any{"type": "string", "enum": []string{"jpeg", "png"}, "description": "图片格式，默认 jpeg"},
		"quality":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "JPEG 质量 1-100，默认 80"},
		"max_width": map[string]any{"type": "integer", "minimum": 1, "description": "可选最大输出宽度（等比缩放以节省视觉 Token）"},
		"region": map[string]any{
			"type":        "object",
			"description": "可选裁剪区域（子会话屏幕像素坐标）",
			"properties": map[string]any{
				"x":      map[string]any{"type": "integer"},
				"y":      map[string]any{"type": "integer"},
				"width":  map[string]any{"type": "integer", "minimum": 1},
				"height": map[string]any{"type": "integer", "minimum": 1},
			},
			"required": []string{"x", "y", "width", "height"},
		},
	}, nil)
}

func toolDefinitions() []toolDefinition {
	defs := []toolDefinition{
		{
			Name:        "session_status",
			Description: "任务开始时先调用，获取 Windows 子会话运行状态、分辨率、Session ID、控制代理连接状态、应用启动及进程结束权限与 AI 控制暂停状态。",
			InputSchema: objSchema(nil, nil),
		},
		{
			Name:        "session_start",
			Description: "仅在 session_status 返回 running=false 时启动 Windows 子会话。已运行时复用现有会话，不会重启。成功返回不代表代理已就绪，请用 session_status 确认 control_agent_online=true。",
			InputSchema: objSchema(nil, nil),
		},
		{
			Name:        "session_stop",
			Description: "仅在用户明确要求时断开当前 Windows 子会话，任务结束后默认保持运行。仅当用户明确要求注销时设置 logoff=true，这会结束子会话内所有进程。",
			InputSchema: objSchema(map[string]any{
				"logoff": map[string]any{"type": "boolean", "description": "是否在断开后注销子会话（默认 false）"},
			}, nil),
		},
		{
			Name:        "session_set_visibility",
			Description: "控制子会话窗口在主桌面上显示或隐藏到后台保活。",
			InputSchema: objSchema(map[string]any{
				"visible": map[string]any{"type": "boolean", "description": "true 显示窗口，false 转入后台保活"},
			}, []string{"visible"}),
		},
		{
			Name:        "process_list",
			Description: "列出子会话内正在运行的进程列表（PID、名称、内存、线程数、路径），支持关键词过滤。",
			InputSchema: objSchema(map[string]any{
				"query": map[string]any{"type": "string", "description": "可选过滤关键词（匹配进程名或 PID）"},
			}, nil),
		},
		{
			Name:        "process_kill",
			Description: "结束子会话中的指定进程（需在 Kurumi 设置中开启「允许 AI 结束进程」授权）。",
			InputSchema: objSchema(map[string]any{
				"pid":  map[string]any{"type": "integer", "description": "目标进程 PID"},
				"tree": map[string]any{"type": "boolean", "description": "是否同时结束整个进程树（默认 false）"},
			}, []string{"pid"}),
		},
		{
			Name:        "screen_capture",
			Description: "截取子会话虚拟桌面画面（后台隐身保活状态下同样可用），返回图片与原始屏幕尺寸。",
			InputSchema: captureSchema(),
		},
		{
			Name:        "mouse_move",
			Description: "将子会话内的鼠标移动到指定像素坐标 (x, y)（基于原始屏幕分辨率）。",
			InputSchema: objSchema(map[string]any{
				"x": map[string]any{"type": "integer", "description": "目标 X 像素坐标"},
				"y": map[string]any{"type": "integer", "description": "目标 Y 像素坐标"},
			}, []string{"x", "y"}),
		},
		{
			Name:        "mouse_click",
			Description: "在子会话内指定坐标 (x, y) 执行鼠标点击（支持左/右/中键与单击/双击）。",
			InputSchema: objSchema(map[string]any{
				"x":      map[string]any{"type": "integer", "description": "目标 X 像素坐标"},
				"y":      map[string]any{"type": "integer", "description": "目标 Y 像素坐标"},
				"button": map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}, "description": "按键，默认 left"},
				"clicks": map[string]any{"type": "integer", "description": "点击次数（1=单击，2=双击），默认 1"},
			}, []string{"x", "y"}),
		},
		{
			Name:        "mouse_drag",
			Description: "在子会话内从起点 (from_x, from_y) 按住鼠标拖拽到终点 (to_x, to_y)。",
			InputSchema: objSchema(map[string]any{
				"from_x": map[string]any{"type": "integer"},
				"from_y": map[string]any{"type": "integer"},
				"to_x":   map[string]any{"type": "integer"},
				"to_y":   map[string]any{"type": "integer"},
				"button": map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}, "description": "拖拽按键，默认 left"},
				"steps":  map[string]any{"type": "integer", "description": "插值步数，默认 12"},
			}, []string{"from_x", "from_y", "to_x", "to_y"}),
		},
		{
			Name:        "mouse_scroll",
			Description: "在子会话内滚动鼠标滚轮（delta_y > 0 向上滚，< 0 向下滚；可选先移动到 x,y）。",
			InputSchema: objSchema(map[string]any{
				"x":       map[string]any{"type": "integer", "description": "可选滚动位置 X"},
				"y":       map[string]any{"type": "integer", "description": "可选滚动位置 Y"},
				"delta_x": map[string]any{"type": "integer", "description": "水平滚动格数"},
				"delta_y": map[string]any{"type": "integer", "description": "垂直滚动格数"},
			}, nil),
		},
		{
			Name:        "keyboard_type",
			Description: "向子会话当前焦点输入框键入文本。成功仅表示已提交，未验证应用内容；保存前请回读。",
			InputSchema: objSchema(map[string]any{
				"expected_hwnd": map[string]any{"type": "integer", "minimum": 1, "description": "仅当前台窗口匹配时输入"},
				"settle_ms":     map[string]any{"type": "integer", "minimum": 0, "maximum": 5000, "description": "提交后等待毫秒数，默认 150，超过 256 字符默认 1000；等待不代表内容已验证"},
				"text":          map[string]any{"type": "string", "description": "要输入的文本内容"},
			}, []string{"text"}),
		},
		{
			Name:        "keyboard_hotkey",
			Description: "向子会话发送组合快捷键（例如 [\"Ctrl\", \"C\"]、[\"Alt\", \"F4\"]、[\"Win\", \"R\"] 或 [\"Enter\"]）。",
			InputSchema: objSchema(map[string]any{
				"expected_hwnd": map[string]any{"type": "integer", "minimum": 1, "description": "仅当前台窗口匹配时输入"},
				"keys": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "按键名数组，支持 Ctrl/Alt/Shift/Win/Enter/Tab/Esc/Backspace/Delete/Space/Up/Down/Left/Right/F1-F12/A-Z/0-9",
				},
			}, []string{"keys"}),
		},
		{
			Name:        "window_list",
			Description: "枚举子会话内所有可见窗口的句柄（hwnd）、标题、类名、PID、位置尺寸及焦点状态。",
			InputSchema: objSchema(map[string]any{"main_only": map[string]any{"type": "boolean", "description": "仅显示应用主窗口，排除系统窗口和弹窗，默认 false"}, "include_system": map[string]any{"type": "boolean", "description": "包含桌面、任务栏和输入体验等系统窗口，默认 true"}}, nil),
		},
		{
			Name:        "window_focus",
			Description: "将子会话内的指定窗口恢复并切换到前台焦点。",
			InputSchema: objSchema(map[string]any{
				"hwnd": map[string]any{"type": "integer", "description": "目标窗口句柄（从 window_list 获取）"},
			}, []string{"hwnd"}),
		},
		{
			Name:        "clipboard_get",
			Description: "读取子会话当前的文本剪贴板内容。",
			InputSchema: objSchema(nil, nil),
		},
		{
			Name:        "clipboard_set",
			Description: "设置子会话的文本剪贴板内容。",
			InputSchema: objSchema(map[string]any{
				"text": map[string]any{"type": "string", "description": "要写入剪贴板的文本"},
			}, []string{"text"}),
		},
		{
			Name:        "app_launch",
			Description: "仅创建进程，返回 PID 不代表窗口已出现。图形应用优先 app_open，网址用 browser_open。需允许 AI 启动应用。",
			InputSchema: objSchema(map[string]any{
				"path":     map[string]any{"type": "string", "description": "程序路径或命令名（如 notepad.exe）"},
				"args":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选启动参数"},
				"work_dir": map[string]any{"type": "string", "description": "可选工作目录"},
			}, []string{"path"}),
		},
	}
	return append(defs, desktopTools()...)
}

func objSchema(props map[string]any, required []string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func isReadOnlyTool(name string) bool {
	switch name {
	case "session_status", "process_list", "screen_capture", "window_list", "clipboard_get", "desktop_inspect", "window_wait":
		return true
	default:
		return false
	}
}

func jsonTextResult(v any) callToolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errorToolResult(err.Error())
	}
	return callToolResult{
		Content: []contentItem{{Type: "text", Text: string(b)}},
	}
}

func errorToolResult(msg string) callToolResult {
	return callToolResult{
		Content: []contentItem{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func decodeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func (s *Server) executeTool(ctx context.Context, name string, rawArgs json.RawMessage) callToolResult {
	res := s.runTool(ctx, name, rawArgs)
	if res.IsError && len(res.Content) > 0 {
		res.StructuredContent = classifyFailure(name, res.Content[0].Text)
	}
	return res
}

func (s *Server) runTool(ctx context.Context, name string, rawArgs json.RawMessage) callToolResult {
	if s.backend == nil {
		return errorToolResult("Kurumi MCP 后端未初始化")
	}

	if s.IsPaused() && !isReadOnlyTool(name) {
		return errorToolResult("AI 控制已暂停，请在 Kurumi 主控台或子会话标题栏点击「恢复 AI」后再试")
	}

	switch name {
	case "session_status":
		st, err := s.backend.SessionStatus(ctx)
		if err != nil {
			return errorToolResult(err.Error())
		}
		st.MCPControlPaused = s.IsPaused()
		st.Permissions = SessionPermissions{AppLaunch: s.backend.AllowAppLaunch(), ProcessKill: s.backend.AllowProcessKill()}
		return jsonTextResult(st)

	case "session_start":
		if err := s.backend.StartSession(ctx); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "message": "已处理启动请求（已运行时复用原会话），请用 session_status 确认控制代理就绪"})

	case "session_stop":
		var p struct {
			Logoff bool `json:"logoff"`
		}
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.StopSession(ctx, p.Logoff); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "logoff": p.Logoff})

	case "session_set_visibility":
		var p struct {
			Visible bool `json:"visible"`
		}
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		return s.setVisibility(ctx, p.Visible)

	case "process_list":
		var p struct {
			Query string `json:"query"`
		}
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		list, err := s.backend.ListProcesses(ctx, p.Query)
		if err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"count": len(list), "processes": list})

	case "process_kill":
		if !s.backend.AllowProcessKill() {
			return errorToolResult("权限受限：未在 Kurumi 设置 → AI MCP 中启用「允许 AI 结束进程」")
		}
		var p struct {
			PID  uint32 `json:"pid"`
			Tree bool   `json:"tree"`
		}
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if p.PID == 0 {
			return errorToolResult("参数错误: pid 必须大于 0")
		}
		if err := s.backend.KillProcess(ctx, p.PID, p.Tree); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "pid": p.PID, "tree": p.Tree})

	case "screen_capture", "desktop_inspect":
		var p agentctrl.ScreenCaptureParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		var res agentctrl.ScreenCaptureResult
		if err := s.backend.CallAgent(ctx, agentctrl.MethodScreenCapture, p, &res); err != nil {
			return errorToolResult(err.Error())
		}
		return s.screenResult(ctx, res, name == "desktop_inspect")

	case "mouse_move":
		var p agentctrl.MouseMoveParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodMouseMove, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "x": p.X, "y": p.Y})

	case "mouse_click":
		var p agentctrl.MouseClickParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodMouseClick, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "x": p.X, "y": p.Y})

	case "mouse_drag":
		var p agentctrl.MouseDragParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodMouseDrag, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true})

	case "mouse_scroll":
		var p agentctrl.MouseScrollParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodMouseScroll, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true})

	case "keyboard_type":
		var p agentctrl.KeyboardTypeParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if p.SettleMS != nil && (*p.SettleMS < 0 || *p.SettleMS > 5000) {
			return errorToolResult("settle_ms 必须在 0-5000 之间")
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodKeyboardType, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "status": "submitted", "verified": false, "length": len([]rune(p.Text))})

	case "keyboard_hotkey":
		var p agentctrl.KeyboardHotkeyParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodKeyboardKey, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true, "keys": p.Keys})

	case "window_list":
		var p struct {
			MainOnly      bool  `json:"main_only"`
			IncludeSystem *bool `json:"include_system"`
		}
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		wins, err := s.windows(ctx)
		if err != nil {
			return errorToolResult(err.Error())
		}
		out := make([]agentctrl.WindowInfo, 0, len(wins))
		for _, w := range wins {
			if (p.MainOnly || p.IncludeSystem != nil && !*p.IncludeSystem) && systemWindow(w) {
				continue
			}
			if p.MainOnly && (w.Popup || !mainCandidate(w) || w.ClassName == "#32770") {
				continue
			}
			out = append(out, w)
		}
		return jsonTextResult(agentctrl.WindowListResult{Windows: out})

	case "window_focus":
		var p agentctrl.WindowFocusParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodWindowFocus, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		// Also verify older agents which only acknowledge the request.
		wins, err := s.windows(ctx)
		if err != nil {
			return errorToolResult(err.Error())
		}
		var actual uint64
		for _, w := range wins {
			if w.Focused && !w.Minimized {
				actual = w.HWND
				break
			}
		}
		if actual == 0 || actual != p.HWND {
			return errorToolResult(fmt.Sprintf("FOCUS_NOT_ACQUIRED: 请求窗口 %d，实际前台 %d", p.HWND, actual))
		}
		return jsonTextResult(map[string]any{"ok": true, "hwnd": p.HWND, "focused_hwnd": actual, "focused": true, "verified": true})

	case "clipboard_get":
		var res agentctrl.ClipboardResult
		if err := s.backend.CallAgent(ctx, agentctrl.MethodClipboardGet, nil, &res); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(res)

	case "clipboard_set":
		var p agentctrl.ClipboardSetParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if err := s.backend.CallAgent(ctx, agentctrl.MethodClipboardSet, p, nil); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"ok": true})

	case "window_wait", "app_open", "browser_open", "browser_navigate":
		return s.desktopAction(ctx, name, rawArgs)
	case "app_launch":
		if !s.backend.AllowAppLaunch() {
			return errorToolResult("权限受限：未在 Kurumi 设置 → AI MCP 中启用「允许 AI 启动应用」")
		}
		var p agentctrl.AppLaunchParams
		if err := decodeArgs(rawArgs, &p); err != nil {
			return errorToolResult("参数错误: " + err.Error())
		}
		if strings.TrimSpace(p.Path) == "" {
			return errorToolResult("参数错误: path 不能为空")
		}
		var res agentctrl.AppLaunchResult
		if err := s.backend.CallAgent(ctx, agentctrl.MethodAppLaunch, p, &res); err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{"pid": res.PID, "window_verified": false})

	default:
		return errorToolResult(fmt.Sprintf("未知 MCP 工具: %s", name))
	}
}
