// Package speech runs the owner-selected local decoder in the existing OS sandbox.
package speech

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/z-chenhao/assistant/internal/computer/sandbox"
)

const MaxAudioBytes = 20 << 20
const ModelDigest = "921e4cf8686fdd993dcd081a5da5b6c365bfde1162e72b08d75ac75289920b1f"

var (
	ErrFormat    = errors.New("unsupported audio format or size for the selected audio plugin")
	ErrSilence   = errors.New("no speech detected in recording")
	ErrModel     = errors.New("the official ggml-tiny.en model is missing or has a different digest")
	ErrEngine    = errors.New("whisper-cli 1.9.2 or the local OS sandbox is unavailable")
	ErrInference = errors.New("local transcription failed")
	ErrOutput    = errors.New("local recognizer produced incompatible output")
)

type Format struct {
	Channels   uint16
	SampleRate uint32
	DurationMS int64
}

// InspectWAV bounds work using the actual number of complete PCM frames.
func InspectWAV(wav []byte) (Format, error) {
	return inspectWAV(wav, 16)
}

func InspectWAV24(wav []byte) (Format, error) {
	return inspectWAV(wav, 24)
}

func inspectWAV(wav []byte, bits uint16) (Format, error) {
	var format Format
	if len(wav) < 44 || len(wav) > MaxAudioBytes || string(wav[:4]) != "RIFF" || int64(binary.LittleEndian.Uint32(wav[4:8])) != int64(len(wav)-8) || string(wav[8:12]) != "WAVE" {
		return Format{}, ErrFormat
	}
	var frameBytes uint16
	var samples []byte
	for pos := 12; pos < len(wav); {
		if len(wav)-pos < 8 {
			return Format{}, ErrFormat
		}
		size := int64(binary.LittleEndian.Uint32(wav[pos+4:]))
		end := int64(pos+8) + size
		if end > int64(len(wav)) {
			return Format{}, ErrFormat
		}
		chunk := wav[pos+8 : end]
		switch string(wav[pos : pos+4]) {
		case "fmt ":
			if frameBytes != 0 || len(chunk) < 16 || binary.LittleEndian.Uint16(chunk[14:]) != bits {
				return Format{}, ErrFormat
			}
			format.Channels = binary.LittleEndian.Uint16(chunk[2:])
			format.SampleRate = binary.LittleEndian.Uint32(chunk[4:])
			if format.Channels < 1 || format.Channels > 2 || (format.SampleRate != 16000 && format.SampleRate != 44100 && format.SampleRate != 48000) {
				return Format{}, ErrFormat
			}
			if binary.LittleEndian.Uint16(chunk) != 1 && !(bits == 24 && extensiblePCM24(chunk, format.Channels)) {
				return Format{}, ErrFormat
			}
			frameBytes = format.Channels * (bits / 8)
			if binary.LittleEndian.Uint16(chunk[12:]) != frameBytes || binary.LittleEndian.Uint32(chunk[8:]) != format.SampleRate*uint32(frameBytes) {
				return Format{}, ErrFormat
			}
		case "data":
			if samples != nil || frameBytes == 0 {
				return Format{}, ErrFormat
			}
			samples = chunk
		}
		pos = int(end + size%2)
		if pos > len(wav) {
			return Format{}, ErrFormat
		}
	}
	if frameBytes == 0 || len(samples)%int(frameBytes) != 0 {
		return Format{}, ErrFormat
	}
	frames := int64(len(samples) / int(frameBytes))
	rate := int64(format.SampleRate)
	if frames*1000 < rate || frames > rate*600 {
		return Format{}, ErrFormat
	}
	format.DurationMS = (frames*1000 + rate - 1) / rate
	for _, sample := range samples {
		if sample != 0 {
			return format, nil
		}
	}
	return Format{}, ErrSilence
}

func extensiblePCM24(chunk []byte, channels uint16) bool {
	const pcmGUID = "\x01\x00\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
	if len(chunk) != 40 || binary.LittleEndian.Uint16(chunk) != 0xfffe || binary.LittleEndian.Uint16(chunk[16:]) != 22 || binary.LittleEndian.Uint16(chunk[18:]) != 24 || string(chunk[24:]) != pcmGUID {
		return false
	}
	mask := binary.LittleEndian.Uint32(chunk[20:])
	return mask == 0 || channels == 1 && mask == 4 || channels == 2 && mask == 3
}

func Run(ctx context.Context, audio []byte, model string) ([]byte, error) {
	exe, err := exec.LookPath("whisper-cli")
	if err != nil || sandbox.Check() != nil {
		return nil, ErrEngine
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || !filepath.IsAbs(exe) {
		return nil, ErrEngine
	}
	root, err := os.MkdirTemp("", "steward-transcribe-")
	if err != nil {
		return nil, ErrInference
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, ErrInference
	}
	source, err := os.OpenFile(model, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrModel
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 77704715 {
		return nil, ErrModel
	}
	modelCopy := filepath.Join(root, "model.bin")
	f, err := os.OpenFile(modelCopy, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, ErrInference
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(source, info.Size()+1))
	closeErr := f.Close()
	if closeErr != nil || err != nil || n != info.Size() || hex.EncodeToString(digest.Sum(nil)) != ModelDigest {
		return nil, ErrModel
	}
	if bytes.HasPrefix(audio, []byte("fLaC")) {
		return runDecoder(ctx, exe, root, bytes.NewReader(audio))
	}
	input := filepath.Join(root, "input.wav")
	if err = os.WriteFile(input, audio, 0600); err != nil {
		return nil, ErrInference
	}
	return runDecoder(ctx, exe, root, nil)
}
func runDecoder(ctx context.Context, exe, root string, stdin io.Reader) ([]byte, error) {
	modelCopy, input := filepath.Join(root, "model.bin"), filepath.Join(root, "input.wav")
	if stdin != nil {
		input = "-"
	}
	readRoots := []string{}
	if strings.HasPrefix(exe, "/opt/homebrew/") {
		readRoots = append(readRoots, "/opt/homebrew")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	prefix := filepath.Join(root, "output")
	// Bind the adapter to the official CLI output captured by the fixture.
	probe, err := sandbox.Command(ctx, exe, []string{"--version"}, readRoots, root, root)
	if err != nil {
		return nil, ErrEngine
	}
	env := []string{"LANG=C", "LC_ALL=C", "HOME=" + root, "TMPDIR=" + root, "PATH=/usr/bin:/bin"}
	probe.Env = env
	probe.Dir = root
	version := sandbox.NewOutput(8192)
	probe.Stdout = version
	probe.Stderr = version
	if _, err := sandbox.Run(probe, syscall.SIGKILL); err != nil || version.Overflow() || !strings.Contains("\n"+string(version.Bytes())+"\n", "\nwhisper.cpp version: 1.9.2\n") {
		return nil, ErrEngine
	}
	cmd, err := sandbox.Command(ctx, exe, []string{"-m", modelCopy, "-f", input, "-oj", "-of", prefix, "-l", "en", "-ng", "-np", "-t", "2"}, readRoots, root, root)
	if err != nil {
		return nil, ErrEngine
	}
	cmd.Env = env
	cmd.Dir = root
	cmd.Stdin = stdin
	if _, err = sandbox.Run(cmd, syscall.SIGKILL); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrInference
	}
	out, err := os.OpenFile(prefix+".json", os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrOutput
	}
	defer out.Close()
	info, err := out.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 1<<20 {
		return nil, ErrOutput
	}
	raw, err := io.ReadAll(io.LimitReader(out, (1<<20)+1))
	if err != nil || len(raw) == 0 || len(raw) > 1<<20 {
		return nil, ErrOutput
	}
	return raw, nil
}
