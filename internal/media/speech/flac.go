package speech

import "encoding/binary"

// InspectFLAC admits native 16 kHz mono PCM streams whose STREAMINFO declares
// a bounded decoded frame count. whisper.cpp 1.9.2 uses that count to limit
// the output allocation and number of frames read from miniaudio.
func InspectFLAC(data []byte) (Format, error) {
	const streamInfoBytes = 34
	if len(data) < 4+4+streamInfoBytes+6 || len(data) > MaxAudioBytes || string(data[:4]) != "fLaC" || data[4]&0x7f != 0 || flacBlockLength(data[4:8]) != streamInfoBytes {
		return Format{}, ErrFormat
	}
	info := data[8 : 8+streamInfoBytes]
	minBlock, maxBlock := binary.BigEndian.Uint16(info), binary.BigEndian.Uint16(info[2:])
	if minBlock < 16 || maxBlock < minBlock || maxBlock > 4608 {
		return Format{}, ErrFormat
	}
	properties := binary.BigEndian.Uint64(info[10:])
	rate := properties >> 44
	channels := ((properties >> 41) & 7) + 1
	bits := ((properties >> 36) & 31) + 1
	frames := properties & ((1 << 36) - 1)
	if rate != 16000 || channels != 1 || bits != 16 || frames < 16 || frames > 600*16000 {
		return Format{}, ErrFormat
	}
	last := data[4]&0x80 != 0
	offset := 8 + streamInfoBytes
	seen := [5]bool{}
	for blocks := 1; !last; blocks++ {
		if blocks >= 64 || len(data)-offset < 4 {
			return Format{}, ErrFormat
		}
		header := data[offset : offset+4]
		kind := header[0] & 0x7f
		length := flacBlockLength(header)
		switch kind {
		case 1: // Padding.
		case 3, 4: // Seek table and Vorbis comment.
			if seen[kind] || kind == 3 && length%18 != 0 || kind == 4 && length < 8 {
				return Format{}, ErrFormat
			}
			seen[kind] = true
		default:
			return Format{}, ErrFormat
		}
		last = header[0]&0x80 != 0
		offset += 4 + length
		if offset > 1<<20 || offset > len(data) {
			return Format{}, ErrFormat
		}
	}
	if len(data)-offset < 6 || data[offset] != 0xff || data[offset+1]&0xfe != 0xf8 {
		return Format{}, ErrFormat
	}
	return Format{Channels: 1, SampleRate: 16000, DurationMS: int64((frames + 15) / 16)}, nil
}

func flacBlockLength(header []byte) int {
	return int(header[1])<<16 | int(header[2])<<8 | int(header[3])
}
