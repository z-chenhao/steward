package speech

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestSpeechAVIExtractsOnlyBoundedOriginalPCMTrack(t *testing.T) {
	chunk := func(id string, content []byte) []byte {
		out := make([]byte, 8+len(content)+len(content)%2)
		copy(out, id)
		binary.LittleEndian.PutUint32(out[4:], uint32(len(content)))
		copy(out[8:], content)
		return out
	}
	list := func(id string, chunks ...[]byte) []byte {
		return chunk("LIST", append([]byte(id), bytes.Join(chunks, nil)...))
	}
	stream := func(kind string, scale, rate, start, length, sampleSize uint32) []byte {
		header := make([]byte, 56)
		copy(header, kind)
		for i, value := range []uint32{scale, rate, start, length} {
			binary.LittleEndian.PutUint32(header[20+4*i:], value)
		}
		binary.LittleEndian.PutUint32(header[44:], sampleSize)
		return chunk("strh", header)
	}
	main := make([]byte, 56)
	binary.LittleEndian.PutUint32(main[16:], 1)
	binary.LittleEndian.PutUint32(main[24:], 2)
	pcm := []byte{1, 0, 1, 0, 0x80, 0x3e, 0, 0, 0, 0x7d, 0, 0, 2, 0, 16, 0}
	picture := list("strl", stream("vids", 1, 1, 0, 1, 0), chunk("strf", make([]byte, 40)))
	video := chunk("00dc", []byte("opaque video"))
	samples := make([]byte, 32000)
	samples[10] = 100
	makeAVI := func(start, declared uint32, audioChunks ...[]byte) []byte {
		audio := list("strl", stream("auds", 2, 32000, start, declared, 2), chunk("strf", pcm))
		header := list("hdrl", chunk("avih", main), picture, audio)
		movie := list("movi", append([][]byte{video}, audioChunks...)...)
		return chunk("RIFF", append(append([]byte("AVI "), header...), movie...))
	}
	good := makeAVI(0, 16000, chunk("01wb", samples[:1024]), chunk("01wb", samples[1024:]))
	format, wav, err := UnwrapAVI(good)
	if err != nil || format != (Format{Channels: 1, SampleRate: 16000, DurationMS: 1000}) || !bytes.Equal(wav[44:], samples) {
		t.Fatal(format, err)
	}
	for name, video := range map[string][]byte{
		"offset audio":    makeAVI(1, 16000, chunk("01wb", samples)),
		"missing audio":   makeAVI(0, 16000),
		"bad alignment":   makeAVI(0, 16000, chunk("01wb", samples[:1023]), chunk("01wb", samples[1023:])),
		"false duration":  makeAVI(0, 16001, chunk("01wb", samples)),
		"over duration":   makeAVI(0, 600*16000+1, chunk("01wb", samples)),
		"truncated movie": good[:len(good)-1],
	} {
		t.Run(name, func(t *testing.T) {
			if _, wav, err := UnwrapAVI(video); !errors.Is(err, ErrFormat) || len(wav) != 0 {
				t.Fatal("invalid clip produced decoder input", err)
			}
		})
	}
}
