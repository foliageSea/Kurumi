//go:build windows

package inputbridge

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pipeAccessOutbound     = 0x00000002
	pipeTypeByte           = 0x00000000
	pipeWait               = 0x00000000
	pipeUnlimitedInstances = 255
	errorPipeConnected     = windows.Errno(535)
)

var (
	modKernel32Pipe         = windows.NewLazySystemDLL("kernel32.dll")
	procCreateNamedPipeW    = modKernel32Pipe.NewProc("CreateNamedPipeW")
	procConnectNamedPipe    = modKernel32Pipe.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipe = modKernel32Pipe.NewProc("DisconnectNamedPipe")
	procCancelIoEx          = modKernel32Pipe.NewProc("CancelIoEx")
)

// Server listens on PipeName for a child-session input agent and streams low-latency mouse packets.
// Uses a unidirectional outbound pipe so writes never contend with blocking reads.
type Server struct {
	pipeName string
	onChange func(connected bool)

	mu           sync.Mutex
	pipe         windows.Handle
	listenH      windows.Handle
	connected    atomic.Bool
	closed       atomic.Bool
	disconnected chan struct{}

	sendCh chan Packet
	doneCh chan struct{}
}

// NewServer creates and starts a named-pipe input bridge server.
func NewServer(onChange func(connected bool)) *Server {
	return NewServerNamed(PipeName, onChange)
}

// NewServerNamed creates a server on a custom pipe name (useful for isolated tests).
func NewServerNamed(pipeName string, onChange func(connected bool)) *Server {
	s := &Server{
		pipeName:     pipeName,
		onChange:     onChange,
		disconnected: make(chan struct{}, 1),
		sendCh:       make(chan Packet, 256),
		doneCh:       make(chan struct{}),
	}
	go s.acceptLoop()
	go s.writeLoop()
	return s
}

// IsConnected returns true when a child-session input agent is actively attached.
func (s *Server) IsConnected() bool {
	return s != nil && s.connected.Load()
}

// Send queues a packet for non-blocking delivery to the connected child-session agent.
// Returns false if no agent is connected.
func (s *Server) Send(pkt Packet) bool {
	if s == nil || !s.connected.Load() || s.closed.Load() {
		return false
	}
	select {
	case s.sendCh <- pkt:
		return true
	default:
		if pkt.Type == PacketMove {
			return true
		}
		select {
		case <-s.sendCh:
		default:
		}
		select {
		case s.sendCh <- pkt:
		default:
		}
		return true
	}
}

// Close shuts down the server and releases pipe handles.
func (s *Server) Close() {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return
	}
	close(s.doneCh)

	s.mu.Lock()
	if s.listenH != 0 && s.listenH != windows.InvalidHandle {
		_, _, _ = procCancelIoEx.Call(uintptr(s.listenH), 0)
		_ = windows.CloseHandle(s.listenH)
		s.listenH = 0
	}
	if s.pipe != 0 && s.pipe != windows.InvalidHandle {
		_, _, _ = procDisconnectNamedPipe.Call(uintptr(s.pipe))
		_ = windows.CloseHandle(s.pipe)
		s.pipe = 0
	}
	s.mu.Unlock()
	s.setConnected(false)
}

func (s *Server) setConnected(v bool) {
	if s.connected.Swap(v) != v && s.onChange != nil {
		go s.onChange(v)
	}
}

func (s *Server) dropPipe(h windows.Handle) {
	s.mu.Lock()
	if s.pipe == h && h != 0 && h != windows.InvalidHandle {
		_, _, _ = procDisconnectNamedPipe.Call(uintptr(h))
		_ = windows.CloseHandle(h)
		s.pipe = 0
		s.mu.Unlock()
		s.setConnected(false)
		select {
		case s.disconnected <- struct{}{}:
		default:
		}
		return
	}
	s.mu.Unlock()
}

func (s *Server) acceptLoop() {
	namePtr, err := windows.UTF16PtrFromString(s.pipeName)
	if err != nil {
		return
	}

	for !s.closed.Load() {
		hRaw, _, _ := procCreateNamedPipeW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			pipeAccessOutbound,
			pipeTypeByte|pipeWait,
			pipeUnlimitedInstances,
			4096,
			0,
			0,
			0,
		)
		h := windows.Handle(hRaw)
		if h == windows.InvalidHandle || h == 0 {
			time.Sleep(500 * time.Millisecond)
			continue
		}

		s.mu.Lock()
		if s.closed.Load() {
			s.mu.Unlock()
			_ = windows.CloseHandle(h)
			return
		}
		s.listenH = h
		s.mu.Unlock()

		r1, _, lastErr := procConnectNamedPipe.Call(uintptr(h), 0)
		connected := r1 != 0 || errors.Is(lastErr, errorPipeConnected)

		s.mu.Lock()
		s.listenH = 0
		if !connected || s.closed.Load() {
			s.mu.Unlock()
			_ = windows.CloseHandle(h)
			if s.closed.Load() {
				return
			}
			continue
		}
		if s.pipe != 0 && s.pipe != windows.InvalidHandle {
			_, _, _ = procDisconnectNamedPipe.Call(uintptr(s.pipe))
			_ = windows.CloseHandle(s.pipe)
		}
		s.pipe = h
		s.mu.Unlock()

		// Drain stale disconnect signals.
		select {
		case <-s.disconnected:
		default:
		}

		s.setConnected(true)

		// Wait until writeLoop detects pipe broken or server closes.
		select {
		case <-s.doneCh:
			return
		case <-s.disconnected:
		}
	}
}

func (s *Server) writeLoop() {
	var buf [PacketSize]byte
	pingTicker := time.NewTicker(2 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-s.doneCh:
			return
		case <-pingTicker.C:
			if s.connected.Load() {
				s.writePacket(Packet{Type: PacketPing}, &buf)
			}
		case pkt := <-s.sendCh:
			// Coalesce consecutive queued move deltas to avoid flooding during 4k/8k Hz polling.
			if pkt.Type == PacketMove {
			coalesce:
				for {
					select {
					case next := <-s.sendCh:
						if next.Type == PacketMove {
							pkt.DX += next.DX
							pkt.DY += next.DY
							continue
						}
						if pkt.DX != 0 || pkt.DY != 0 {
							s.writePacket(pkt, &buf)
						}
						pkt = next
						break coalesce
					default:
						break coalesce
					}
				}
			}
			if pkt.Type == PacketMove && pkt.DX == 0 && pkt.DY == 0 {
				continue
			}
			s.writePacket(pkt, &buf)
		}
	}
}

func (s *Server) writePacket(pkt Packet, buf *[PacketSize]byte) {
	s.mu.Lock()
	h := s.pipe
	s.mu.Unlock()
	if h == 0 || h == windows.InvalidHandle {
		return
	}

	pkt.Encode(buf[:])
	var written uint32
	if err := windows.WriteFile(h, buf[:], &written, nil); err != nil {
		s.dropPipe(h)
	}
}
