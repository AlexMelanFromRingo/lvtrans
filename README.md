# lvtrans

Lossless video transcoder for batch folders, built around NVIDIA NVENC/NVDEC
hardware acceleration (with automatic software fallback). Point it at a
directory of videos and it re-encodes every file with a **lossless** codec —
bit-exact, verified — while leaving resolution, frame rate, and audio
untouched, writing results into a separate output directory that mirrors the
input's folder structure.

Cross-platform: Windows and Linux. Written in Go, zero third-party
dependencies — it drives `ffmpeg`/`ffprobe` as subprocesses.

## Why

Batch tools like HandBrake typically run one encode stream at a time, which
often leaves a modern GPU's NVENC block well under 100% utilization. `lvtrans`
runs multiple `ffmpeg` jobs concurrently (`-jobs N`) so a folder of many files
can actually saturate the hardware encoder, instead of one file trickling
through it at a time.

"Lossless" here is not a marketing word — it's mechanically enforced. After
every encode, `lvtrans` decodes both the source and the output to
[`ffmpeg -f framemd5`](https://ffmpeg.org/ffmpeg-formats.html#framemd5) and
compares the per-frame checksums. If they don't match exactly, the file is
marked `failed` and nothing is silently trusted. Resolution and frame rate
are cross-checked the same way via `ffprobe`.

## How it works

1. **Scan** the input directory recursively for known video extensions.
2. **Detect hardware**: probe whether `hevc_nvenc` lossless encoding actually
   works on this machine (not just whether the flag exists — NVENC has real
   minimum-dimension and per-codec lossless-mode restrictions). Falls back to
   `libx265`/`libx264` if no working NVENC is found.
3. **Plan** one job per file: destination path mirrors the source's relative
   path into the output directory, same extension by default.
4. **Encode** each job with `-preset lossless -rc constqp -qp 0` (NVENC) or
   the equivalent CPU-encoder flags, full-GPU decode→encode pipeline via
   `-hwaccel cuda -hwaccel_output_format cuda` when hardware is available.
   Audio and subtitles are always stream-copied, never re-encoded. If
   hardware decode or the destination container rejects a stream, the job
   retries automatically (falls back to software decode, or switches
   container to `.mkv`) before giving up.
5. **Verify** losslessness via framemd5 comparison, and resolution/fps via
   `ffprobe` cross-check.
6. **Decide**: if the lossless re-encode ended up *larger* than the source
   (common when the source was already lossy — camera footage, screen
   recordings, etc. — since a truly lossless codec must faithfully encode
   even compressed noise), the original file is kept byte-for-byte instead.
   `-always-transcode` disables this and always keeps the re-encoded result.
7. **Report**: a `_report.json` in the output directory records the outcome
   of every file (status, sizes, codec, hw/sw path, timing) and doubles as a
   resume manifest — rerunning `lvtrans` on the same input/output skips files
   that were already correctly processed with the same size/mtime/codec/
   config, so an interrupted batch (Ctrl-C included — it shuts down cleanly
   and saves progress incrementally) can be resumed instead of restarted.

## Install

Requires `ffmpeg` and `ffprobe` on `PATH` (or pointed to explicitly via
`-ffmpeg`/`-ffprobe`).

**Linux (Ubuntu/Debian):**
```bash
sudo apt install ffmpeg
```
For NVENC support, install NVIDIA's proprietary driver (the distro package
usually suffices; verify with `ffmpeg -encoders | grep nvenc`).

**Windows:** download an ffmpeg build with NVENC support (e.g. from
[gyan.dev](https://www.gyan.dev/ffmpeg/builds/) or
[BtbN's builds](https://github.com/BtbN/FFmpeg-Builds)), add its `bin/`
directory to `PATH`. An up-to-date NVIDIA driver provides NVENC/NVDEC.

**Build lvtrans from source** (Go 1.22+):
```bash
git clone https://github.com/AlexMelanFromRingo/lvtrans.git
cd lvtrans
make build-all      # writes dist/lvtrans-linux-amd64 and dist/lvtrans-windows-amd64.exe
# or, for the host platform only:
go build -o lvtrans ./cmd/lvtrans
```

## Usage

```bash
lvtrans -input /path/to/videos -output /path/to/videos-lossless
```

Flags:

| Flag | Default | Meaning |
|---|---|---|
| `-input` | *(required)* | Directory to scan recursively |
| `-output` | *(required)* | Destination directory (must not be inside `-input`) |
| `-codec` | `hevc` | Target codec: `h264` or `hevc` |
| `-jobs` | `2` | Concurrent ffmpeg processes — tune this to your GPU |
| `-always-transcode` | off | Keep the re-encoded output even if it's larger than the source |
| `-force` | off | Ignore the previous `_report.json` and re-encode everything |
| `-no-verify` | off | Skip the framemd5 lossless verification step (faster, less safe) |
| `-dry-run` | off | Print the planned jobs without encoding anything |
| `-ffmpeg` | `ffmpeg` | Path to the ffmpeg binary |
| `-ffprobe` | `ffprobe` | Path to the ffprobe binary |

### Tuning `-jobs`

There's no reliable way to query "how many concurrent NVENC sessions will
saturate this GPU" — it depends on resolution and content. Start at `2`,
watch `nvidia-smi dmon` (or `nvidia-smi -q -d UTILIZATION`) while a batch
runs, and raise `-jobs` until encoder utilization stops climbing.

## Why H.264/HEVC only, not AV1

NVENC's AV1 encoder does not implement a lossless mode on any current
generation of hardware — confirmed both empirically (the driver returns
`Lossless encoding not supported` for `av1_nvenc`) and by NVIDIA staff on
their developer forums. Only the H.264 and HEVC NVENC blocks support
`qp=0`/lossless. This is a hardware limitation, not something a newer ffmpeg
build changes.

## License

lvtrans itself has no license file yet — treat it as all-rights-reserved by
the author until one is added. See [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md)
for the licensing of ffmpeg/ffprobe (invoked as subprocesses, not linked) and
NVIDIA's NVENC/NVDEC, which lvtrans depends on at runtime but does not bundle
or link against.
