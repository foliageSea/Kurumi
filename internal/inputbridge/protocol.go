package inputbridge

import "encoding/binary"

const (
	// PipeName is the fixed local named pipe shared between the host UI and the child-session input agent.
	PipeName = `\\.\pipe\KurumiInput`

	// PacketSize is the fixed binary wire size of each input event (zero-allocation framing).
	PacketSize = 16
)

// PacketType identifies the mouse input event category.
type PacketType uint16

const (
	PacketMove   PacketType = 1
	PacketButton PacketType = 2
	PacketWheel  PacketType = 3
	PacketHWheel PacketType = 4
	PacketPing   PacketType = 5
)

// Packet carries one low-latency relative mouse event from host to child session.
type Packet struct {
	Type  PacketType
	Flags uint16 // Win32 MOUSEEVENTF_* button bit for PacketButton
	DX    int32  // Relative horizontal delta (mickeys/pixels)
	DY    int32  // Relative vertical delta
	Data  int32  // Wheel delta or XBUTTON1/XBUTTON2 identifier
}

// Encode serializes p into dst (must be at least PacketSize bytes).
func (p Packet) Encode(dst []byte) {
	binary.LittleEndian.PutUint16(dst[0:2], uint16(p.Type))
	binary.LittleEndian.PutUint16(dst[2:4], p.Flags)
	binary.LittleEndian.PutUint32(dst[4:8], uint32(p.DX))
	binary.LittleEndian.PutUint32(dst[8:12], uint32(p.DY))
	binary.LittleEndian.PutUint32(dst[12:16], uint32(p.Data))
}

// DecodePacket parses a PacketSize-byte buffer into a Packet.
func DecodePacket(src []byte) Packet {
	return Packet{
		Type:  PacketType(binary.LittleEndian.Uint16(src[0:2])),
		Flags: binary.LittleEndian.Uint16(src[2:4]),
		DX:    int32(binary.LittleEndian.Uint32(src[4:8])),
		DY:    int32(binary.LittleEndian.Uint32(src[8:12])),
		Data:  int32(binary.LittleEndian.Uint32(src[12:16])),
	}
}
