//go:build windows

package agentctrl

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"
	"unsafe"
)

func TestInputStructSizes64Bit(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(winMouseInput{}); got != 40 {
			t.Fatalf("expected winMouseInput size 40, got %d", got)
		}
		if got := unsafe.Sizeof(winKeybdInput{}); got != 40 {
			t.Fatalf("expected winKeybdInput size 40, got %d", got)
		}
	}
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := []byte(`{"id":"1","method":"ping"}`)
	if err := WriteFrame(&buf, want); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("frame mismatch: got %q want %q", got, want)
	}
}

func TestLookupVirtualKey(t *testing.T) {
	for _, k := range []string{"Ctrl", "Alt", "Shift", "Win", "Enter", "Esc", "F12", "a", "9", "PageDown"} {
		if _, ok := lookupVirtualKey(k); !ok {
			t.Fatalf("expected key %q to resolve", k)
		}
	}
	if _, ok := lookupVirtualKey("NotAKey"); ok {
		t.Fatalf("unexpected match for invalid key")
	}
}

func TestServerAgentPingOverNamedPipe(t *testing.T) {
	pipeName := fmt.Sprintf(`\\.\pipe\KurumiControlTest-%d`, time.Now().UnixNano())
	connectedCh := make(chan bool, 4)

	srv := NewServerNamed(pipeName, func(connected bool) {
		select {
		case connectedCh <- connected:
		default:
		}
	})
	defer srv.Close()

	go func() {
		_ = RunAgent(pipeName, false)
	}()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case c := <-connectedCh:
			if c {
				goto connected
			}
		case <-deadline:
			t.Fatalf("timed out waiting for agent control pipe connection")
		}
	}

connected:
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var pong map[string]bool
	if err := srv.Call(ctx, MethodPing, nil, &pong); err != nil {
		t.Fatalf("Call(ping) failed: %v", err)
	}
	if !pong["ok"] {
		t.Fatalf("unexpected ping response: %+v", pong)
	}

	var wl WindowListResult
	if err := srv.Call(ctx, MethodWindowList, nil, &wl); err != nil {
		t.Fatalf("Call(window_list) failed: %v", err)
	}
}
