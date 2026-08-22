package bhproto

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	Version    = byte(0x03)
	HeaderSize = 8
)

type Frame struct {
	Subtype byte
	Flags   byte
	Body    []byte
}

func WriteFrame(w io.Writer, subtype, flags byte, body []byte) error {
	header := make([]byte, HeaderSize)
	header[0] = Version
	header[2] = subtype
	header[3] = flags
	binary.BigEndian.PutUint32(header[4:], uint32(HeaderSize+len(body)))
	if _, err := w.Write(header); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

func ReadFrame(r io.Reader) (Frame, error) {
	header := make([]byte, HeaderSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return Frame{}, err
	}
	if header[0] != Version {
		return Frame{}, fmt.Errorf("unexpected bhproto version %#x", header[0])
	}
	total := binary.BigEndian.Uint32(header[4:])
	if total < HeaderSize || total > 16*1024*1024 {
		return Frame{}, fmt.Errorf("invalid bhproto frame length %d", total)
	}
	body := make([]byte, int(total)-HeaderSize)
	if _, err := io.ReadFull(r, body); err != nil {
		return Frame{}, err
	}
	return Frame{Subtype: header[2], Flags: header[3], Body: body}, nil
}
