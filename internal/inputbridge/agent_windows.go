//go:build windows

package inputbridge

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	inputMouse           = 0
	mouseEventFMove      = 0x0001
	mouseEventFWheel     = 0x0800
	mouseEventFHWheel    = 0x01000
	wtsClientProtocolTyp = 16
	wtsProtocolRDP       = 2
)

var (
	modUser32Input          = windows.NewLazySystemDLL("user32.dll")
	procSendInput           = modUser32Input.NewProc("SendInput")
	modKernel32Sess         = windows.NewLazySystemDLL("kernel32.dll")
	procWTSGetActiveConsole = modKernel32Sess.NewProc("WTSGetActiveConsoleSessionId")
	procPidToSessionId      = modKernel32Sess.NewProc("ProcessIdToSessionId")
	modWtsAgent             = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSQuerySessInfo    = modWtsAgent.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMem          = modWtsAgent.NewProc("WTSFreeMemory")
)

// winInput matches the exact 64-bit Windows INPUT struct layout (40 bytes) for MOUSEINPUT.
type winInput struct {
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

// IsRunningInChildSession returns true when the current process executes inside an RDP child session
// rather than the primary physical console desktop.
func IsRunningInChildSession() bool {
	var sid uint32
	pid := windows.GetCurrentProcessId()
	r1, _, _ := procPidToSessionId.Call(uintptr(pid), uintptr(unsafe.Pointer(&sid)))
	if r1 == 0 || sid == 0 {
		return false
	}
	consoleSID, _, _ := procWTSGetActiveConsole.Call()
	if sid == uint32(consoleSID) {
		return false
	}

	// Verify session protocol is RDP (2) so we never run unnecessarily in non-RDP contexts.
	var buf unsafe.Pointer
	var bytesReturned uint32
	ok, _, _ := procWTSQuerySessInfo.Call(
		0,
		uintptr(sid),
		wtsClientProtocolTyp,
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&bytesReturned)),
	)
	if ok != 0 && buf != nil {
		defer procWTSFreeMem.Call(uintptr(buf))
		if bytesReturned >= 2 {
			proto := *(*uint16)(buf)
			return proto == wtsProtocolRDP
		}
	}
	return true
}

// RunAgent connects to the host Kurumi named pipe and injects received mouse packets via SendInput.
// When onlyChildSession is true, the process exits immediately if launched on the primary console desktop.
func RunAgent(pipeName string, onlyChildSession bool) error {
	if pipeName == "" {
		pipeName = PipeName
	}
	if onlyChildSession && !IsRunningInChildSession() {
		return nil
	}

	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return err
	}

	var buf [PacketSize]byte
	for {
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ,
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

		// Connected: stream packets until pipe closes.
		for {
			if err := readFull(h, buf[:]); err != nil {
				break
			}
			pkt := DecodePacket(buf[:])
			injectMousePacket(pkt)
		}
		_ = windows.CloseHandle(h)
		time.Sleep(500 * time.Millisecond)
	}
}

func readFull(h windows.Handle, dst []byte) error {
	off := 0
	for off < len(dst) {
		var n uint32
		if err := windows.ReadFile(h, dst[off:], &n, nil); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("pipe EOF")
		}
		off += int(n)
	}
	return nil
}

func injectMousePacket(pkt Packet) {
	var in winInput
	in.Type = inputMouse

	switch pkt.Type {
	case PacketMove:
		if pkt.DX == 0 && pkt.DY == 0 {
			return
		}
		in.DX = pkt.DX
		in.DY = pkt.DY
		in.Flags = mouseEventFMove
	case PacketButton:
		if pkt.Flags == 0 {
			return
		}
		in.Flags = uint32(pkt.Flags)
		in.MouseData = uint32(pkt.Data)
	case PacketWheel:
		if pkt.Data == 0 {
			return
		}
		in.Flags = mouseEventFWheel
		in.MouseData = uint32(pkt.Data)
	case PacketHWheel:
		if pkt.Data == 0 {
			return
		}
		in.Flags = mouseEventFHWheel
		in.MouseData = uint32(pkt.Data)
	default:
		return
	}

	procSendInput.Call(
		1,
		uintptr(unsafe.Pointer(&in)),
		unsafe.Sizeof(in),
	)
}
