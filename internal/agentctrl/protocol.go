package agentctrl

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

const (
	// PipeName is the bidirectional local named pipe shared between the host MCP server
	// and the child-session control agent.
	PipeName = `\\.\pipe\KurumiControl`

	// MaxFrameSize caps a single RPC frame payload at 32 MiB (ample for high-res PNG captures).
	MaxFrameSize = 32 * 1024 * 1024
)

// RPC method names supported by the child-session control agent.
const (
	MethodPing          = "ping"
	MethodScreenCapture = "screen_capture"
	MethodMouseMove     = "mouse_move"
	MethodMouseClick    = "mouse_click"
	MethodMouseDrag     = "mouse_drag"
	MethodMouseScroll   = "mouse_scroll"
	MethodKeyboardType  = "keyboard_type"
	MethodKeyboardKey   = "keyboard_hotkey"
	MethodWindowList    = "window_list"
	MethodWindowFocus   = "window_focus"
	MethodClipboardGet  = "clipboard_get"
	MethodClipboardSet  = "clipboard_set"
	MethodAppLaunch     = "app_launch"
)

// Request is a single RPC call sent from host to child-session agent.
type Request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is the matching reply returned by the child-session agent.
type Response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// WriteFrame writes a 4-byte little-endian length prefix followed by payload.
func WriteFrame(w io.Writer, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return fmt.Errorf("frame size %d exceeds limit %d", len(payload), MaxFrameSize)
	}
	var hdr [4]byte
	binary.LittleEndian.PutUint32(hdr[:], uint32(len(payload)))
	if err := writeAll(w, hdr[:]); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	return writeAll(w, payload)
}

// ReadFrame reads one length-prefixed frame from r.
func ReadFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(hdr[:])
	if n > MaxFrameSize {
		return nil, fmt.Errorf("incoming frame size %d exceeds limit %d", n, MaxFrameSize)
	}
	buf := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
	}
	return buf, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// --- Method payloads ---

type CaptureRegion struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type ScreenCaptureParams struct {
	Format   string         `json:"format,omitempty"`    // "jpeg" (default) or "png"
	Quality  int            `json:"quality,omitempty"`   // JPEG quality 1..100 (default 80)
	MaxWidth int            `json:"max_width,omitempty"` // Optional aspect-preserving downscale width
	Region   *CaptureRegion `json:"region,omitempty"`
}

func (p *ScreenCaptureParams) UnmarshalJSON(data []byte) error {
	type plain ScreenCaptureParams
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields["quality"] != nil && (v.Quality < 1 || v.Quality > 100) {
		return fmt.Errorf("quality 必须在 1-100 之间")
	}
	if fields["max_width"] != nil && v.MaxWidth < 1 {
		return fmt.Errorf("max_width 必须为正整数")
	}
	if fields["format"] != nil && v.Format != "jpeg" && v.Format != "png" {
		return fmt.Errorf("format 仅支持 jpeg 或 png")
	}
	if raw := fields["region"]; raw != nil {
		var r struct{ X, Y *int }
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if v.Region == nil || r.X == nil || r.Y == nil || v.Region.Width <= 0 || v.Region.Height <= 0 {
			return fmt.Errorf("region 必须包含 x、y 和正整数 width、height")
		}
	}
	*p = ScreenCaptureParams(v)
	return nil
}

type ScreenCaptureResult struct {
	Requested    *CaptureRegion `json:"requested_region,omitempty"`
	Actual       *CaptureRegion `json:"actual_region,omitempty"`
	Width        int            `json:"width"`
	Height       int            `json:"height"`
	ScreenWidth  int            `json:"screen_width"`
	ScreenHeight int            `json:"screen_height"`
	Format       string         `json:"format"`
	MimeType     string         `json:"mime_type"`
	DataBase64   string         `json:"data_base64"`
}

type MouseMoveParams struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type MouseClickParams struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Button string `json:"button,omitempty"` // "left" (default), "right", "middle"
	Clicks int    `json:"clicks,omitempty"` // 1 (default) or 2
}

type MouseDragParams struct {
	FromX  int    `json:"from_x"`
	FromY  int    `json:"from_y"`
	ToX    int    `json:"to_x"`
	ToY    int    `json:"to_y"`
	Button string `json:"button,omitempty"` // "left" (default), "right", "middle"
	Steps  int    `json:"steps,omitempty"`  // interpolation steps (default 12)
}

type MouseScrollParams struct {
	X      *int `json:"x,omitempty"`
	Y      *int `json:"y,omitempty"`
	DeltaX int  `json:"delta_x,omitempty"` // notches: positive right, negative left
	DeltaY int  `json:"delta_y,omitempty"` // notches: positive up, negative down
}

type KeyboardTypeParams struct {
	SettleMS     *int   `json:"settle_ms,omitempty"`
	ExpectedHWND uint64 `json:"expected_hwnd,omitempty"`
	Text         string `json:"text"`
}

type KeyboardHotkeyParams struct {
	ExpectedHWND uint64   `json:"expected_hwnd,omitempty"`
	Keys         []string `json:"keys"`
}

type WindowInfo struct {
	OwnerHWND  uint64 `json:"owner_hwnd,omitempty"`
	ToolWindow bool   `json:"is_tool_window,omitempty"`
	Popup      bool   `json:"is_popup,omitempty"`
	Exe        string `json:"exe,omitempty"`
	HWND       uint64 `json:"hwnd"`
	Title      string `json:"title"`
	ClassName  string `json:"class_name"`
	PID        uint32 `json:"pid"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Minimized  bool   `json:"minimized"`
	Focused    bool   `json:"focused"`
}

type WindowListResult struct {
	Windows []WindowInfo `json:"windows"`
}

type WindowFocusParams struct {
	HWND uint64 `json:"hwnd"`
}

type ClipboardResult struct {
	Text string `json:"text"`
}

type ClipboardSetParams struct {
	Text string `json:"text"`
}

type AppLaunchParams struct {
	Path    string   `json:"path"`
	Args    []string `json:"args,omitempty"`
	WorkDir string   `json:"work_dir,omitempty"`
}

type AppLaunchResult struct {
	PID int `json:"pid"`
}
