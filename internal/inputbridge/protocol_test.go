//go:build windows

package inputbridge

import (
	"fmt"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPacketEncodeDecode(t *testing.T) {
	orig := Packet{
		Type:  PacketMove,
		Flags: 0x0002,
		DX:    -42,
		DY:    128,
		Data:  -120,
	}
	var buf [PacketSize]byte
	orig.Encode(buf[:])
	got := DecodePacket(buf[:])
	if got != orig {
		t.Fatalf("roundtrip mismatch: got %+v, want %+v", got, orig)
	}
}

func TestWinInputStructSize64Bit(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(winInput{}); got != 40 {
			t.Fatalf("expected 64-bit INPUT size 40 bytes, got %d", got)
		}
	}
}

func TestNamedPipeServerClientRoundTrip(t *testing.T) {
	pipeName := fmt.Sprintf(`\\.\pipe\KurumiInputTest_%d`, time.Now().UnixNano())
	connCh := make(chan bool, 4)
	srv := NewServerNamed(pipeName, func(connected bool) {
		connCh <- connected
	})
	defer srv.Close()

	// Wait briefly for CreateNamedPipeW in acceptLoop.
	time.Sleep(80 * time.Millisecond)

	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		t.Fatal(err)
	}
	client, err := windows.CreateFile(
		namePtr,
		windows.GENERIC_READ,
		0, nil, windows.OPEN_EXISTING, 0, 0,
	)
	if err != nil {
		t.Fatalf("client connect pipe failed: %v", err)
	}
	defer windows.CloseHandle(client)

	select {
	case c := <-connCh:
		if !c {
			t.Fatalf("expected connected=true")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for server connection callback")
	}

	sent := Packet{Type: PacketMove, DX: 15, DY: -23}
	if !srv.Send(sent) {
		t.Fatalf("Server.Send returned false")
	}

	var buf [PacketSize]byte
	if err := readFull(client, buf[:]); err != nil {
		t.Fatalf("client readFull failed: %v", err)
	}
	got := DecodePacket(buf[:])
	if got != sent {
		t.Fatalf("received packet mismatch: got %+v, want %+v", got, sent)
	}
}
