//go:build windows

package agentctrl

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventFMove        = 0x0001
	mouseEventFLeftDown    = 0x0002
	mouseEventFLeftUp      = 0x0004
	mouseEventFRightDown   = 0x0008
	mouseEventFRightUp     = 0x0010
	mouseEventFMiddleDown  = 0x0020
	mouseEventFMiddleUp    = 0x0040
	mouseEventFWheel       = 0x0800
	mouseEventFHWheel      = 0x1000
	mouseEventFVirtualDesk = 0x4000
	mouseEventFAbsolute    = 0x8000

	keyEventFExtendedKey = 0x0001
	keyEventFKeyUp       = 0x0002
	keyEventFUnicode     = 0x0004

	wheelDelta = 120
)

var (
	modUser32Input = windows.NewLazySystemDLL("user32.dll")
	procSendInput  = modUser32Input.NewProc("SendInput")
)

// winMouseInput matches 64-bit Windows INPUT (40 bytes) for INPUT_MOUSE.
type winMouseInput struct {
	Type      uint32
	_pad0     uint32
	DX        int32
	DY        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_pad1     uint32
	ExtraInfo uintptr
}

// winKeybdInput matches 64-bit Windows INPUT (40 bytes) for INPUT_KEYBOARD.
type winKeybdInput struct {
	Type      uint32
	_pad0     uint32
	WVk       uint16
	WScan     uint16
	Flags     uint32
	Time      uint32
	_pad1     uint32
	ExtraInfo uintptr
	_padTail  [8]byte
}

func sendMouseEvents(events []winMouseInput) error {
	if len(events) == 0 {
		return nil
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	if sent == 0 {
		return fmt.Errorf("SendInput(mouse) 失败: %w", err)
	}
	return nil
}

func sendKeybdEvents(events []winKeybdInput) error {
	if len(events) == 0 {
		return nil
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	if int(sent) != len(events) {
		return fmt.Errorf("SendInput(keyboard) 仅提交 %d/%d 个事件，不要重复输入: %v", sent, len(events), err)
	}
	return nil
}

func absMouseCoords(x, y int) (int32, int32, error) {
	vx, vy, vw, vh := virtualScreenBounds()
	return mapPoint(x, y, vx, vy, vw, vh)
}

func mapPoint(x, y, vx, vy, vw, vh int) (int32, int32, error) {
	if vw <= 0 || vh <= 0 || x < vx || y < vy || x >= vx+vw || y >= vy+vh {
		return 0, 0, fmt.Errorf("OUT_OF_BOUNDS: 坐标 (%d,%d) 超出虚拟桌面 (%d,%d) %dx%d", x, y, vx, vy, vw, vh)
	}
	nx := int32(math.Round(float64(x-vx) * 65535 / float64(max(1, vw-1))))
	ny := int32(math.Round(float64(y-vy) * 65535 / float64(max(1, vh-1))))
	return nx, ny, nil
}

func mouseButtonFlags(button string) (down, up uint32, err error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return mouseEventFLeftDown, mouseEventFLeftUp, nil
	case "right":
		return mouseEventFRightDown, mouseEventFRightUp, nil
	case "middle":
		return mouseEventFMiddleDown, mouseEventFMiddleUp, nil
	default:
		return 0, 0, fmt.Errorf("不支持的鼠标按键 %q（支持 left/right/middle）", button)
	}
}

func handleMouseMove(p MouseMoveParams) error {
	nx, ny, err := absMouseCoords(p.X, p.Y)
	if err != nil {
		return err
	}
	return sendMouseEvents([]winMouseInput{{
		Type:  inputMouse,
		DX:    nx,
		DY:    ny,
		Flags: mouseEventFMove | mouseEventFAbsolute | mouseEventFVirtualDesk,
	}})
}

func handleMouseClick(p MouseClickParams) error {
	down, up, err := mouseButtonFlags(p.Button)
	if err != nil {
		return err
	}
	clicks := p.Clicks
	if clicks <= 0 {
		clicks = 1
	}
	if clicks > 3 {
		clicks = 3
	}

	if err := handleMouseMove(MouseMoveParams{X: p.X, Y: p.Y}); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)

	for i := 0; i < clicks; i++ {
		if err := sendMouseEvents([]winMouseInput{
			{Type: inputMouse, Flags: down},
			{Type: inputMouse, Flags: up},
		}); err != nil {
			return err
		}
		if i+1 < clicks {
			time.Sleep(45 * time.Millisecond)
		}
	}
	return nil
}

func handleMouseDrag(p MouseDragParams) error {
	// Validate the destination before moving or pressing a button.
	if _, _, err := absMouseCoords(p.ToX, p.ToY); err != nil {
		return err
	}
	down, up, err := mouseButtonFlags(p.Button)
	if err != nil {
		return err
	}
	steps := p.Steps
	if steps <= 0 {
		steps = 12
	}
	if steps > 60 {
		steps = 60
	}

	if err := handleMouseMove(MouseMoveParams{X: p.FromX, Y: p.FromY}); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)
	if err := sendMouseEvents([]winMouseInput{{Type: inputMouse, Flags: down}}); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)

	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		cx := int(math.Round(float64(p.FromX) + float64(p.ToX-p.FromX)*t))
		cy := int(math.Round(float64(p.FromY) + float64(p.ToY-p.FromY)*t))
		if err := handleMouseMove(MouseMoveParams{X: cx, Y: cy}); err != nil {
			_ = sendMouseEvents([]winMouseInput{{Type: inputMouse, Flags: up}})
			return err
		}
		time.Sleep(8 * time.Millisecond)
	}
	return sendMouseEvents([]winMouseInput{{Type: inputMouse, Flags: up}})
}

func handleMouseScroll(p MouseScrollParams) error {
	if (p.X == nil) != (p.Y == nil) {
		return fmt.Errorf("滚动坐标 x 和 y 必须同时提供")
	}
	if p.X != nil && p.Y != nil {
		if err := handleMouseMove(MouseMoveParams{X: *p.X, Y: *p.Y}); err != nil {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	var evs []winMouseInput
	if p.DeltaY != 0 {
		evs = append(evs, winMouseInput{
			Type:      inputMouse,
			MouseData: uint32(int32(p.DeltaY * wheelDelta)),
			Flags:     mouseEventFWheel,
		})
	}
	if p.DeltaX != 0 {
		evs = append(evs, winMouseInput{
			Type:      inputMouse,
			MouseData: uint32(int32(p.DeltaX * wheelDelta)),
			Flags:     mouseEventFHWheel,
		})
	}
	return sendMouseEvents(evs)
}

func handleKeyboardType(p KeyboardTypeParams) error {
	if p.Text == "" {
		return nil
	}
	// Normalize CRLF to LF so we don't send double Enter presses.
	text := strings.ReplaceAll(p.Text, "\r\n", "\n")
	target := p.ExpectedHWND
	if target == 0 {
		target = foreground()
	}
	// Keep the serial agent pipe occupied during the grace period. This is
	// not a receipt from the target application.
	ms := 150
	if len([]rune(text)) > 256 {
		ms = 1000
	}
	if p.SettleMS != nil {
		ms = *p.SettleMS
	}
	if ms < 0 || ms > 5000 {
		return fmt.Errorf("settle_ms 必须在 0-5000 之间")
	}
	err := typeBatches(text, func(batch []winKeybdInput) error {
		if err := checkTarget(target); err != nil {
			return err
		}
		if err := sendKeybdEvents(batch); err != nil {
			return err
		}
		time.Sleep(12 * time.Millisecond)
		return checkTarget(target)
	})
	if err != nil {
		return err
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return checkTarget(target)
}

func foreground() uint64 { h, _, _ := procGetForegroundWindow.Call(); return uint64(h) }
func checkTarget(want uint64) error {
	if got := foreground(); got == 0 || got != want {
		return fmt.Errorf("FOCUS_CHANGED: 预期窗口 %d，实际 %d，停止输入", want, got)
	}
	return nil
}

// Flush only between runes, keeping surrogate pairs and key releases together.
func typeBatches(text string, send func([]winKeybdInput) error) error {
	evs := make([]winKeybdInput, 0, 64)
	submitted, count := 0, 0
	flush := func() error {
		if len(evs) == 0 {
			return nil
		}
		if err := send(evs); err != nil {
			return fmt.Errorf("已完成 %d 字符，当前批次可能已提交，请先核对: %w", submitted, err)
		}
		submitted += count
		count = 0
		evs = evs[:0]
		return nil
	}
	for _, r := range text {
		if len(evs)+2*utf16.RuneLen(r) > cap(evs) {
			if err := flush(); err != nil {
				return err
			}
		}
		count++
		switch r {
		case '\n':
			evs = append(evs,
				winKeybdInput{Type: inputKeyboard, WVk: 0x0D},
				winKeybdInput{Type: inputKeyboard, WVk: 0x0D, Flags: keyEventFKeyUp},
			)
		case '\t':
			evs = append(evs,
				winKeybdInput{Type: inputKeyboard, WVk: 0x09},
				winKeybdInput{Type: inputKeyboard, WVk: 0x09, Flags: keyEventFKeyUp},
			)
		default:
			for _, u := range utf16.Encode([]rune{r}) {
				evs = append(evs,
					winKeybdInput{Type: inputKeyboard, WScan: u, Flags: keyEventFUnicode},
					winKeybdInput{Type: inputKeyboard, WScan: u, Flags: keyEventFUnicode | keyEventFKeyUp},
				)
			}
		}
	}
	return flush()
}

type vkSpec struct {
	vk       uint16
	extended bool
}

func lookupVirtualKey(name string) (vkSpec, bool) {
	k := strings.ToLower(strings.TrimSpace(name))
	if len(k) == 1 {
		ch := k[0]
		if ch >= 'a' && ch <= 'z' {
			return vkSpec{vk: uint16(ch - 'a' + 'A')}, true
		}
		if ch >= '0' && ch <= '9' {
			return vkSpec{vk: uint16(ch)}, true
		}
		switch ch {
		case '-':
			return vkSpec{vk: 0xBD}, true
		case '=':
			return vkSpec{vk: 0xBB}, true
		case '[':
			return vkSpec{vk: 0xDB}, true
		case ']':
			return vkSpec{vk: 0xDD}, true
		case '\\':
			return vkSpec{vk: 0xDC}, true
		case ';':
			return vkSpec{vk: 0xBA}, true
		case '\'':
			return vkSpec{vk: 0xDE}, true
		case ',':
			return vkSpec{vk: 0xBC}, true
		case '.':
			return vkSpec{vk: 0xBE}, true
		case '/':
			return vkSpec{vk: 0xBF}, true
		case '`':
			return vkSpec{vk: 0xC0}, true
		case ' ':
			return vkSpec{vk: 0x20}, true
		}
	}

	switch k {
	case "ctrl", "control", "lctrl":
		return vkSpec{vk: 0x11}, true
	case "rctrl":
		return vkSpec{vk: 0xA3, extended: true}, true
	case "alt", "menu", "lalt":
		return vkSpec{vk: 0x12}, true
	case "ralt":
		return vkSpec{vk: 0xA5, extended: true}, true
	case "shift", "lshift":
		return vkSpec{vk: 0x10}, true
	case "rshift":
		return vkSpec{vk: 0xA1}, true
	case "win", "super", "meta", "cmd", "lwin":
		return vkSpec{vk: 0x5B, extended: true}, true
	case "rwin":
		return vkSpec{vk: 0x5C, extended: true}, true
	case "enter", "return":
		return vkSpec{vk: 0x0D}, true
	case "tab":
		return vkSpec{vk: 0x09}, true
	case "esc", "escape":
		return vkSpec{vk: 0x1B}, true
	case "space":
		return vkSpec{vk: 0x20}, true
	case "backspace", "bs":
		return vkSpec{vk: 0x08}, true
	case "delete", "del":
		return vkSpec{vk: 0x2E, extended: true}, true
	case "insert", "ins":
		return vkSpec{vk: 0x2D, extended: true}, true
	case "home":
		return vkSpec{vk: 0x24, extended: true}, true
	case "end":
		return vkSpec{vk: 0x23, extended: true}, true
	case "pageup", "pgup":
		return vkSpec{vk: 0x21, extended: true}, true
	case "pagedown", "pgdn":
		return vkSpec{vk: 0x22, extended: true}, true
	case "left":
		return vkSpec{vk: 0x25, extended: true}, true
	case "up":
		return vkSpec{vk: 0x26, extended: true}, true
	case "right":
		return vkSpec{vk: 0x27, extended: true}, true
	case "down":
		return vkSpec{vk: 0x28, extended: true}, true
	case "printscreen", "prtsc":
		return vkSpec{vk: 0x2C, extended: true}, true
	case "capslock":
		return vkSpec{vk: 0x14}, true
	}

	if strings.HasPrefix(k, "f") && len(k) >= 2 && len(k) <= 3 {
		var n int
		if _, err := fmt.Sscanf(k, "f%d", &n); err == nil && n >= 1 && n <= 24 {
			return vkSpec{vk: uint16(0x6F + n)}, true
		}
	}
	return vkSpec{}, false
}

func handleKeyboardHotkey(p KeyboardHotkeyParams) error {
	if p.ExpectedHWND != 0 {
		if err := checkTarget(p.ExpectedHWND); err != nil {
			return err
		}
	}
	if len(p.Keys) == 0 {
		return fmt.Errorf("keys 不能为空")
	}
	specs := make([]vkSpec, 0, len(p.Keys))
	for _, raw := range p.Keys {
		// Allow single-string combos like "Ctrl+C" as well as ["Ctrl", "C"].
		parts := strings.Split(raw, "+")
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			spec, ok := lookupVirtualKey(part)
			if !ok {
				return fmt.Errorf("未知按键名称: %q", part)
			}
			specs = append(specs, spec)
		}
	}
	if len(specs) == 0 {
		return fmt.Errorf("未解析到有效按键")
	}

	downs := make([]winKeybdInput, 0, len(specs))
	for _, s := range specs {
		var flags uint32
		if s.extended {
			flags |= keyEventFExtendedKey
		}
		downs = append(downs, winKeybdInput{
			Type:  inputKeyboard,
			WVk:   s.vk,
			Flags: flags,
		})
	}
	if err := sendKeybdEvents(downs); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)

	ups := make([]winKeybdInput, 0, len(specs))
	for i := len(specs) - 1; i >= 0; i-- {
		s := specs[i]
		flags := uint32(keyEventFKeyUp)
		if s.extended {
			flags |= keyEventFExtendedKey
		}
		ups = append(ups, winKeybdInput{
			Type:  inputKeyboard,
			WVk:   s.vk,
			Flags: flags,
		})
	}
	return sendKeybdEvents(ups)
}
