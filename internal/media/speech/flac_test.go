package speech

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestSpeechFLACBoundsDeclaredFramesAndMetadata(t *testing.T) {
	base := make([]byte, 42, 48)
	copy(base, "fLaC")
	base[4], base[7] = 0x80, 34
	binary.BigEndian.PutUint16(base[8:], 4096)
	binary.BigEndian.PutUint16(base[10:], 4096)
	const profile = (16000 << 44) | (15 << 36)
	binary.BigEndian.PutUint64(base[18:], profile|56080)
	frameStart := []byte{0xff, 0xf8, 0xc5, 0x08, 0x00, 0x6f}
	valid := append(bytes.Clone(base), frameStart...)
	if got, err := InspectFLAC(valid); err != nil || got != (Format{Channels: 1, SampleRate: 16000, DurationMS: 3505}) {
		t.Fatal(got, err)
	}
	for _, test := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"zero declared frames", func(b []byte) []byte { binary.BigEndian.PutUint64(b[18:], profile); return b }},
		{"long declared duration", func(b []byte) []byte { binary.BigEndian.PutUint64(b[18:], profile|9600001); return b }},
		{"unsupported rate", func(b []byte) []byte { binary.BigEndian.PutUint64(b[18:], (48000<<44)|(15<<36)|56080); return b }},
		{"oversize block", func(b []byte) []byte { binary.BigEndian.PutUint16(b[10:], 8192); return b }},
		{"truncated frame", func(b []byte) []byte { return b[:len(b)-2] }},
		{"truncated metadata", func(b []byte) []byte { b[4] = 0; return append(b[:42], 0x81, 0, 1, 0, 0, 0) }},
		{"unsupported metadata", func(b []byte) []byte { b[4] = 0; return append(append(b[:42], 0x86, 0, 0, 0), frameStart...) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, err := InspectFLAC(test.edit(bytes.Clone(valid))); !errors.Is(err, ErrFormat) || got != (Format{}) {
				t.Fatal(got, err)
			}
		})
	}
}
