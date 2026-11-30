# Local transcription protocol fixture

The JSON file is unmodified stdout-file output of the official whisper.cpp v1.9.2 CLI on Darwin arm64, using the release sample jfk.wav and the English tiny model. Locations use disposable files. Raw decoder diagnostics are never shown to the product user.

| Input | SHA-256 |
| --- | --- |
| Homebrew whisper-cli 1.9.2 Darwin arm64 executable | 40bca494d49af736058eb3f33cbcebaa020eacf6d0087b623f334946e1ab2128 |
| Official release samples/jfk.wav | 59dfb9a4acb36fe2a2affc14bacbee2920ff435cb13cc314a08c13f66ba7860e |
| ggml-tiny.en.bin | 921e4cf8686fdd993dcd081a5da5b6c365bfde1162e72b08d75ac75289920b1f |

```sh
whisper-cli -m ggml-tiny.en.bin -f jfk.wav -oj -of pinned -l en -ng -np -t 2
```

The sample is approximately eleven seconds. The observed result contains one segment from 0 to 10360 milliseconds. Source material is available in the [official v1.9.2 release](https://github.com/ggml-org/whisper.cpp/tree/v1.9.2) and the [maintainer's model repository](https://huggingface.co/ggerganov/whisper.cpp/blob/main/ggml-tiny.en.bin).

## Stereo PCM

The stereo fixture repeats each sample three times at 48 kHz and copies it into both channels. This keeps the length and content of the public recording. The pinned CLI and model are the same as in the table. The derived WAV SHA-256 is `375e84c431d0ab63ab2a3a0512bf63a5542aea7ffb1f5d67d27290d001835485`. The unmodified JSON output contains a segment from 0 to 10360 ms. [Observed stereo output](whisper-1.9.2-jfk-stereo-48k.json)

Run these commands from the repository root with the official inputs in `evidence/media-web-public`.

```sh
python3 -c 'import pathlib,struct,wave; p=pathlib.Path("evidence/media-web-public"); source=wave.open(str(p/"jfk.wav"),"rb"); samples=source.readframes(source.getnframes()); source.close(); out=wave.open(str(p/"jfk-stereo-48k.wav"),"wb"); out.setparams((2,2,48000,0,"NONE","not compressed")); out.writeframes(b"".join(struct.pack("<hh",v,v)*3 for (v,) in struct.iter_unpack("<h",samples))); out.close()'
whisper-cli -m evidence/media-web-public/ggml-tiny.en.bin -f evidence/media-web-public/jfk-stereo-48k.wav -oj -of evidence/media-web-public/pinned-stereo -l en -ng -np -t 2
```

## Mono FLAC

The source is `LibriSpeech/test-clean/6930/75918/6930-75918-0000.flac` in the OpenSLR SLR12 test-clean archive. LibriSpeech is attributed to Vassil Panayotov, Guoguo Chen, Daniel Povey, and Sanjeev Khudanpur and provided under CC BY 4.0. The FLAC SHA-256 is `9ce35224156f071ab58eb7feb8a5ceae600f6f9f353da2a6cbf797b6b1ac8a23`. Its `STREAMINFO` lists 16 kHz, mono, 16 bits and 56,080 samples. The pinned 1.9.2 CLI reported one segment from 0 to 3420 ms. [OpenSLR corpus and license](https://www.openslr.org/12) [Observed FLAC output](whisper-1.9.2-librispeech-flac.json)

```sh
curl -fLsS https://www.openslr.org/resources/12/test-clean.tar.gz | tar -xzOf - LibriSpeech/test-clean/6930/75918/6930-75918-0000.flac > evidence/media-web-public/librispeech-test-clean.flac
whisper-cli -m evidence/media-web-public/ggml-tiny.en.bin -f - -oj -of evidence/media-web-public/pinned-flac -l en -ng -np -t 2 < evidence/media-web-public/librispeech-test-clean.flac
```
