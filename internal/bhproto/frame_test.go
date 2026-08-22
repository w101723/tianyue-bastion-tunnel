package bhproto

import (
	"bytes"
	"testing"
)

func TestFrameLengthIncludesHeader(t *testing.T) {
	var wire bytes.Buffer
	if err := WriteFrame(&wire, 0x25, 0x01, []byte{0, 1}); err != nil {
		t.Fatal(err)
	}
	want := []byte{0x03, 0x00, 0x25, 0x01, 0x00, 0x00, 0x00, 0x0a, 0x00, 0x01}
	if !bytes.Equal(wire.Bytes(), want) {
		t.Fatalf("wire = %x, want %x", wire.Bytes(), want)
	}
	frame, err := ReadFrame(&wire)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Subtype != 0x25 || frame.Flags != 0x01 || !bytes.Equal(frame.Body, []byte{0, 1}) {
		t.Fatalf("frame = %#v", frame)
	}
}
