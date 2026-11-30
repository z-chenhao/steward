package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/computer/sandbox"
)

func TestSpeechWAVProfileAndSilence(t *testing.T) {
	b := make([]byte, 44+32000)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 32000)
	if _, err := InspectWAV(b); !errors.Is(err, ErrSilence) {
		t.Fatal(err)
	}
	b[250] = 10
	if d, err := InspectWAV(b); err != nil || d != (Format{Channels: 1, SampleRate: 16000, DurationMS: 1000}) {
		t.Fatal(d, err)
	}
	for _, pos := range []int{0, 4, 14, 16, 20, 22, 24, 28, 32, 34, 36, 40} {
		t.Run(string(rune('A'+pos)), func(t *testing.T) {
			copy := append([]byte(nil), b...)
			copy[pos] ^= 0xff
			if _, err := InspectWAV(copy); !errors.Is(err, ErrFormat) {
				t.Fatal(pos, err)
			}
		})
	}
	for _, rate := range []uint32{44100, 48000} {
		stereo := append(append([]byte(nil), b[:44]...), make([]byte, rate*4)...)
		binary.LittleEndian.PutUint32(stereo[4:], uint32(len(stereo)-8))
		binary.LittleEndian.PutUint16(stereo[22:], 2)
		binary.LittleEndian.PutUint32(stereo[24:], rate)
		binary.LittleEndian.PutUint32(stereo[28:], rate*4)
		binary.LittleEndian.PutUint16(stereo[32:], 4)
		binary.LittleEndian.PutUint32(stereo[40:], rate*4)
		stereo[46] = 1 // Only the right channel has a nonzero sample.
		if d, err := InspectWAV(stereo); err != nil || d != (Format{Channels: 2, SampleRate: rate, DurationMS: 1000}) {
			t.Fatal(d, err)
		}
		binary.LittleEndian.PutUint32(stereo[40:], rate*4-2)
		if _, err := InspectWAV(stereo); !errors.Is(err, ErrFormat) {
			t.Fatal("incomplete stereo frame accepted", err)
		}
	}
}

func TestSpeechWAV24ChecksExtensiblePCMAndCompleteFrames(t *testing.T) {
	const samples = 16000 * 3
	b := make([]byte, 68+samples)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	copy(b[16:], []byte{40, 0, 0, 0, 0xfe, 0xff, 1, 0, 0x80, 0x3e, 0, 0, 0x80, 0xbb, 0, 0, 3, 0, 24, 0, 22, 0, 24, 0, 4, 0, 0, 0})
	copy(b[44:], "\x01\x00\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71")
	copy(b[60:], "data")
	binary.LittleEndian.PutUint32(b[64:], samples)
	if _, err := InspectWAV24(b); !errors.Is(err, ErrSilence) {
		t.Fatal(err)
	}
	b[70] = 128
	if got, err := InspectWAV24(b); err != nil || got != (Format{Channels: 1, SampleRate: 16000, DurationMS: 1000}) {
		t.Fatal(got, err)
	}
	if _, err := InspectWAV(b); !errors.Is(err, ErrFormat) {
		t.Fatal("24-bit input was accepted by the historical WAV profile", err)
	}
	for _, offset := range []int{32, 36, 40, 44, 64} {
		bad := bytes.Clone(b)
		bad[offset]--
		if _, err := InspectWAV24(bad); !errors.Is(err, ErrFormat) {
			t.Fatal("unsupported WAV parameters", offset, err)
		}
	}
}

// The negative executables exercise the actual sandbox and command exit path.
// The positive protocol fixture is captured separately from the official binary.
func TestSpeechCommandFailureAndIncompatibleVersion(t *testing.T) {
	if sandbox.Check() != nil {
		t.Skip("OS sandbox required")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "whisper-cli")
	code := `package main
import("fmt";"os")
func main(){
	mode,err:=os.ReadFile("mode");if err!=nil{os.Exit(10)}
	if len(os.Args)==2 && os.Args[1]=="--version" { if string(mode)=="unsupported-version" {fmt.Println("whisper.cpp version: 1.8.0")}else{fmt.Println("whisper.cpp version: 1.9.2")};return }
	if string(mode)=="decode-exit"{os.Exit(2)}
}`
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", exe, src).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want error
	}{{"unsupported-version", ErrEngine}, {"decode-exit", ErrInference}, {"missing-output", ErrOutput}} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(root, "mode"), []byte(tc.name), 0600); err != nil {
				t.Fatal(err)
			}
			_, err = runDecoder(context.Background(), exe, root, nil)
			if err == nil || !errors.Is(err, tc.want) || strings.Contains(err.Error(), root) {
				t.Fatal(err)
			}
		})
	}
}
