package mcpserver

import "strings"

type toolFailure struct {
	OK        bool   `json:"ok"`
	Code      string `json:"error_code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// Existing pipe agents send text, including wrapped errors. Keep that text
// intact for legacy clients; never infer that a mutation can be replayed.
func classifyFailure(tool, msg string) *toolFailure {
	code := "TOOL_ERROR"
	prefix := func(options ...string) bool {
		for _, v := range options {
			if strings.HasPrefix(msg, v) {
				return true
			}
		}
		return false
	}
	switch {
	case prefix("参数错误:", "timeout_ms ", "settle_ms ", "keys 不能为空", "未知按键名称", "不支持的鼠标按键", "滚动坐标", "hwnd 无效", "path 不能为空", "请指定至少", "请提供不带", "browser 仅支持"):
		code = "INVALID_ARGUMENT"
	case prefix("权限受限", "请在 Kurumi 设置", "AI 已暂停或应用启动授权已撤销"):
		code = "PERMISSION_DENIED"
	case prefix("AI 控制已暂停"):
		code = "CONTROL_PAUSED"
	case prefix("子会话控制代理未连接"):
		code = "AGENT_OFFLINE"
	case prefix("子会话尚未启动", "当前没有活动"):
		code = "SESSION_NOT_RUNNING"
	case prefix("另一项窗口操作正在进行"):
		code = "BUSY"
	case prefix("启动应用失败"):
		code = "LAUNCH_FAILED"
	case prefix("窗口句柄 ", "HWND_NOT_FOUND:"):
		code = "HWND_NOT_FOUND"
	case prefix("未找到指定浏览器", "BROWSER_NOT_FOUND:"):
		code = "BROWSER_NOT_FOUND"
	case prefix("OUT_OF_BOUNDS:"):
		code = "OUT_OF_BOUNDS"
	case prefix("FOCUS_NOT_ACQUIRED:"):
		code = "FOCUS_NOT_ACQUIRED"
	case prefix("浏览器已失去焦点", "FOCUS_CHANGED:") || strings.Contains(msg, ": FOCUS_CHANGED:"):
		code = "FOCUS_CHANGED"
	case prefix("未知 MCP 工具"):
		code = "UNKNOWN_TOOL"
	case prefix("TIMEOUT:") || strings.HasSuffix(msg, "context deadline exceeded"):
		code = "TIMEOUT"
	case strings.HasSuffix(msg, "context canceled"):
		code = "CANCELED"
	}
	retry := code == "BUSY" || isReadOnlyTool(tool) && (code == "TIMEOUT" || code == "AGENT_OFFLINE")
	return &toolFailure{Code: code, Message: msg, Retryable: retry}
}
