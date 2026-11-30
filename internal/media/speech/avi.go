package speech

import "encoding/binary"

// UnwrapAVI extracts a single, zero-start PCM audio track from a classic AVI
// with two streams. Only in-file movi chunks supply samples. No video decoder
// or container index participates in extraction.
func UnwrapAVI(video []byte) (Format, []byte, error) {
	if len(video) < 12 || len(video) > MaxAudioBytes || string(video[:4]) != "RIFF" || string(video[8:12]) != "AVI " || binary.LittleEndian.Uint32(video[4:8]) != uint32(len(video)-8) {
		return Format{}, nil, ErrFormat
	}
	var header, movie []byte
	if err := aviChunks(video[12:], func(id string, data []byte) error {
		switch id {
		case "LISThdrl":
			if header != nil {
				return ErrFormat
			}
			header = data
		case "LISTmovi":
			if movie != nil {
				return ErrFormat
			}
			movie = data
		}
		return nil
	}); err != nil || header == nil || movie == nil {
		return Format{}, nil, ErrFormat
	}
	streams := make([]aviStream, 0, 2)
	var mainHeader []byte
	if err := aviChunks(header, func(id string, data []byte) error {
		if id == "avih" {
			if mainHeader != nil || len(data) != 56 || binary.LittleEndian.Uint32(data[24:]) != 2 {
				return ErrFormat
			}
			mainHeader = data
		}
		if id != "LISTstrl" {
			return nil
		}
		if len(streams) == 2 {
			return ErrFormat
		}
		stream, err := readAVIStream(data)
		if err == nil {
			streams = append(streams, stream)
		}
		return err
	}); err != nil || len(streams) != 2 || mainHeader == nil {
		return Format{}, nil, ErrFormat
	}
	videoIndex, audioIndex := 0, 1
	if streams[0].kind == "auds" {
		videoIndex, audioIndex = 1, 0
	}
	picture, audio := streams[videoIndex], streams[audioIndex]
	if picture.kind != "vids" || audio.kind != "auds" || picture.length != binary.LittleEndian.Uint32(mainHeader[16:]) {
		return Format{}, nil, ErrFormat
	}
	pcm := audio.format
	if len(pcm) != 16 && (len(pcm) != 18 || binary.LittleEndian.Uint16(pcm[16:]) != 0) {
		return Format{}, nil, ErrFormat
	}
	block := uint32(binary.LittleEndian.Uint16(pcm[12:]))
	byteRate := binary.LittleEndian.Uint32(pcm[8:])
	if block == 0 || audio.sampleSize != block || uint64(audio.rate)*uint64(block) != uint64(audio.scale)*uint64(byteRate) {
		return Format{}, nil, ErrFormat
	}
	audioID, videoID := byte('0'+audioIndex), byte('0'+videoIndex)
	var frames uint64
	wav := make([]byte, 44)
	if err := aviChunks(movie, func(id string, data []byte) error {
		if id == "JUNK" {
			return nil
		}
		if len(id) != 4 || id[0] != '0' {
			return ErrFormat
		}
		switch {
		case id[1] == audioID && id[2:] == "wb":
			if uint32(len(data))%block != 0 || len(data) > MaxAudioBytes-len(wav) {
				return ErrFormat
			}
			wav = append(wav, data...)
		case id[1] == videoID && (id[2:] == "db" || id[2:] == "dc"):
			frames++
		default:
			return ErrFormat
		}
		return nil
	}); err != nil || frames != uint64(picture.length) || uint64(len(wav)-44) != uint64(audio.length)*uint64(block) {
		return Format{}, nil, ErrFormat
	}
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	copy(wav[20:36], pcm[:16])
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(wav)-44))
	format, err := InspectWAV(wav)
	if err != nil {
		return Format{}, nil, err
	}
	return format, wav, nil
}

type aviStream struct {
	kind                            string
	scale, rate, length, sampleSize uint32
	format                          []byte
}

func readAVIStream(data []byte) (aviStream, error) {
	var stream aviStream
	if err := aviChunks(data, func(id string, chunk []byte) error {
		switch id {
		case "strh":
			if len(chunk) != 56 || stream.kind != "" || binary.LittleEndian.Uint32(chunk[8:])&1 != 0 || binary.LittleEndian.Uint32(chunk[16:]) != 0 || binary.LittleEndian.Uint32(chunk[28:]) != 0 {
				return ErrFormat
			}
			stream.kind = string(chunk[:4])
			stream.scale = binary.LittleEndian.Uint32(chunk[20:])
			stream.rate = binary.LittleEndian.Uint32(chunk[24:])
			stream.length = binary.LittleEndian.Uint32(chunk[32:])
			stream.sampleSize = binary.LittleEndian.Uint32(chunk[44:])
		case "strf":
			if stream.format != nil {
				return ErrFormat
			}
			stream.format = chunk
		}
		return nil
	}); err != nil || stream.format == nil || stream.scale == 0 || stream.rate == 0 || stream.length == 0 || uint64(stream.length)*uint64(stream.scale) > uint64(stream.rate)*600 {
		return aviStream{}, ErrFormat
	}
	return stream, nil
}

func aviChunks(data []byte, visit func(string, []byte) error) error {
	for count := 0; len(data) > 0; count++ {
		if len(data) < 8 || count >= 100_000 {
			return ErrFormat
		}
		size := uint64(binary.LittleEndian.Uint32(data[4:8]))
		padded := size + size%2
		if padded > uint64(len(data)-8) {
			return ErrFormat
		}
		id, contents := string(data[:4]), data[8:8+size]
		if id == "LIST" {
			if len(contents) < 4 {
				return ErrFormat
			}
			id, contents = "LIST"+string(contents[:4]), contents[4:]
		}
		if err := visit(id, contents); err != nil {
			return err
		}
		data = data[8+padded:]
	}
	return nil
}
