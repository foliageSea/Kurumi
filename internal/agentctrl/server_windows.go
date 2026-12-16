//go:build windows

package agentctrl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pipeAccessDuplex       = 0x00000003
	pipeTypeByte           = 0x00000000
	pipeWait               = 0x00000000
	pipeUnlimitedInstances = 255
	errorPipeConnected     = windows.Errno(535)
)

var (
	modKernel32Ctrl         = windows.NewLazySystemDLL("kernel32.dll")
	procCreateNamedPipeW    = modKernel32Ctrl.NewProc("CreateNamedPipeW")
	procConnectNamedPipe    = modKernel32Ctrl.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipe = modKernel32Ctrl.NewProc("DisconnectNamedPipe")
	procPeekNamedPipe       = modKernel32Ctrl.NewProc("PeekNamedPipe")
	procCancelIoEx          = modKernel32Ctrl.NewProc("CancelIoEx")
)

type pipeRW struct {
	h windows.Handle
}

func (p pipeRW) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	var n uint32
	if err := windows.ReadFile(p.h, buf, &n, nil); err != nil {
		return int(n), err
	}
	return int(n), nil
}

func (p pipeRW) Write(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	var n uint32
	if err := windows.WriteFile(p.h, buf, &n, nil); err != nil {
		return int(n), err
	}
	return int(n), nil
}

// Server listens on a bidirectional named pipe for the child-session control agent
// and performs synchronous JSON-RPC calls across the Windows session boundary.
type Server struct {
	pipeName string
	onChange func(connected bool)

	mu           sync.Mutex
	pipe         windows.Handle
	listenH      windows.Handle
	connected    atomic.Bool
	closed       atomic.Bool
	disconnected chan struct{}
	doneCh       chan struct{}

	callMu sync.Mutex
	reqSeq atomic.Uint64
}

// NewServer starts listening on PipeName.
func NewServer(onChange func(connected bool)) *Server {
	return NewServerNamed(PipeName, onChange)
}

// NewServerNamed starts listening on a custom pipe name (useful for isolated tests).
func NewServerNamed(pipeName string, onChange func(connected bool)) *Server {
	s := &Server{
		pipeName:     pipeName,
		onChange:     onChange,
		disconnected: make(chan struct{}, 1),
		doneCh:       make(chan struct{}),
	}
	go s.acceptLoop()
	return s
}

// IsConnected reports whether a child-session control agent is currently connected.
func (s *Server) IsConnected() bool {
	return s != nil && s.connected.Load()
}

// Call invokes a method on the connected child-session agent and decodes the response into out.
func (s *Server) Call(ctx context.Context, method string, params any, out any) error {
	if s == nil || s.closed.Load() {
		return fmt.Errorf("子会话控制服务未启动")
	}

	s.callMu.Lock()
	defer s.callMu.Unlock()

	s.mu.Lock()
	h := s.pipe
	s.mu.Unlock()
	if h == 0 || h == windows.InvalidHandle || !s.connected.Load() {
		return fmt.Errorf("子会话控制代理未连接，请确认子会话已启动并运行代理（Kurumi.exe --input-agent）")
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("编码控制请求参数失败: %w", err)
		}
		rawParams = b
	}

	reqID := fmt.Sprintf("r-%d", s.reqSeq.Add(1))
	reqBytes, err := json.Marshal(Request{
		ID:     reqID,
		Method: method,
		Params: rawParams,
	})
	if err != nil {
		return fmt.Errorf("编码控制请求失败: %w", err)
	}

	// Cancel blocking pipe I/O if context times out or is cancelled.
	ioDone := make(chan struct{})
	var ctxCancelled atomic.Bool
	go func() {
		select {
		case <-ctx.Done():
			ctxCancelled.Store(true)
			_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
		case <-ioDone:
		}
	}()

	rw := pipeRW{h: h}
	if err := WriteFrame(rw, reqBytes); err != nil {
		close(ioDone)
		s.dropPipe(h)
		if ctxCancelled.Load() {
			return ctx.Err()
		}
		return fmt.Errorf("发送子会话控制请求失败: %w", err)
	}

	respBytes, err := ReadFrame(rw)
	close(ioDone)
	if err != nil {
		s.dropPipe(h)
		if ctxCancelled.Load() {
			return ctx.Err()
		}
		return fmt.Errorf("读取子会话控制响应失败: %w", err)
	}

	var resp Response
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return fmt.Errorf("解析子会话控制响应失败: %w", err)
	}
	if resp.ID != reqID {
		return fmt.Errorf("子会话控制响应序号不匹配 (want %s, got %s)", reqID, resp.ID)
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("解析子会话控制结果失败: %w", err)
		}
	}
	return nil
}

// Close shuts down the server and drops any active pipe connection.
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
		_, _, _ = procCancelIoEx.Call(uintptr(s.pipe), 0)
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
			pipeAccessDuplex,
			pipeTypeByte|pipeWait,
			pipeUnlimitedInstances,
			64*1024,
			64*1024,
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

		select {
		case <-s.disconnected:
		default:
		}

		s.setConnected(true)
		s.mu.Unlock()
		s.watchConnection(h)
	}
}

// Peek without consuming RPC frames. Skip busy calls, which detect their own I/O errors.
func (s *Server) watchConnection(h windows.Handle) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.doneCh:
			return
		case <-s.disconnected:
			return
		case <-ticker.C:
			if !s.callMu.TryLock() {
				continue
			}
			s.mu.Lock()
			alive := true
			if s.pipe == h {
				ok, _, _ := procPeekNamedPipe.Call(uintptr(h), 0, 0, 0, 0, 0)
				alive = ok != 0
			}
			s.mu.Unlock()
			if !alive {
				s.dropPipe(h)
			}
			s.callMu.Unlock()
		}
	}
}
