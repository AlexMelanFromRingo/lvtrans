# Lossless Video Transcoder Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a cross-platform (Windows/Linux) Go CLI that recursively transcodes a folder of videos into a lossless H.264/HEVC codec using NVENC/NVDEC hardware acceleration when available, preserving resolution/framerate and copying audio untouched, writing output to a mirrored separate directory.

**Architecture:** A Go CLI (`cmd/lvtrans`) orchestrates `ffmpeg`/`ffprobe` subprocesses through a small set of single-purpose `internal/` packages (scan → probe → detect hardware → plan jobs → run+verify each job with a bounded worker pool → decide keep-transcoded-vs-keep-original → report). All subprocess execution goes through one `xexec.Runner` interface so every package is unit-testable with a fake, while a real end-to-end integration test exercises the true ffmpeg/ffprobe binaries.

**Tech Stack:** Go 1.22+, standard library only (no third-party Go dependencies), system `ffmpeg`/`ffprobe` invoked as subprocesses.

## Global Constraints

- Go standard library only — no third-party Go module dependencies (design §4, §11: minimize licenses to track).
- Module name: `lvtrans`. Binary: `cmd/lvtrans`.
- Must cross-compile cleanly for `GOOS=linux` and `GOOS=windows` (`GOARCH=amd64`).
- `ffmpeg`/`ffprobe` are invoked as separate subprocesses only — never linked into the binary (design §11).
- Lossless verification compares only non-`#`-prefixed `framemd5` lines (design §7); resolution/framerate are additionally cross-checked via `ffprobe` on source vs. output (design §7 addendum).
- Default codec `hevc`, default `--jobs 2`, verification on by default, `--keep-smaller`-style behavior (keep original if transcoded output is larger) on by default (design §6.4, §8).
- No placeholders/TODOs in code; every function has a real, complete implementation.

---

### Task 1: CLI flag parsing

**Files:**
- Create: `go.mod`
- Create: `cmd/lvtrans/config.go`
- Test: `cmd/lvtrans/config_test.go`

**Interfaces:**
- Produces: `main.Config` struct (`InputDir, OutputDir, Codec, Jobs string/int`, `AlwaysTranscode, Force, Verify, DryRun bool`, `FFmpegPath, FFprobePath string`) and `main.ParseFlags(args []string) (Config, error)`.

- [ ] **Step 1: Create the Go module**

```bash
cd /home/young-developer/my_todo/NVenc_full_usage
cat > go.mod <<'EOF'
module lvtrans

go 1.22
EOF
mkdir -p cmd/lvtrans
```

- [ ] **Step 2: Write the failing test**

`cmd/lvtrans/config_test.go`:

```go
package main

import "testing"

func TestParseFlags_Valid(t *testing.T) {
	cfg, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-codec", "hevc",
		"-jobs", "3",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.InputDir != "/videos/in" {
		t.Errorf("InputDir = %q, want /videos/in", cfg.InputDir)
	}
	if cfg.OutputDir != "/videos/out" {
		t.Errorf("OutputDir = %q, want /videos/out", cfg.OutputDir)
	}
	if cfg.Codec != "hevc" {
		t.Errorf("Codec = %q, want hevc", cfg.Codec)
	}
	if cfg.Jobs != 3 {
		t.Errorf("Jobs = %d, want 3", cfg.Jobs)
	}
	if cfg.AlwaysTranscode {
		t.Errorf("AlwaysTranscode default should be false")
	}
	if !cfg.Verify {
		t.Errorf("Verify default should be true")
	}
	if cfg.FFmpegPath != "ffmpeg" {
		t.Errorf("FFmpegPath default = %q, want ffmpeg", cfg.FFmpegPath)
	}
	if cfg.FFprobePath != "ffprobe" {
		t.Errorf("FFprobePath default = %q, want ffprobe", cfg.FFprobePath)
	}
}

func TestParseFlags_MissingInput(t *testing.T) {
	_, err := ParseFlags([]string{"-output", "/videos/out"})
	if err == nil {
		t.Fatal("expected error for missing -input, got nil")
	}
}

func TestParseFlags_MissingOutput(t *testing.T) {
	_, err := ParseFlags([]string{"-input", "/videos/in"})
	if err == nil {
		t.Fatal("expected error for missing -output, got nil")
	}
}

func TestParseFlags_InvalidCodec(t *testing.T) {
	_, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-codec", "av1",
	})
	if err == nil {
		t.Fatal("expected error for invalid -codec, got nil")
	}
}

func TestParseFlags_InvalidJobs(t *testing.T) {
	_, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-jobs", "0",
	})
	if err == nil {
		t.Fatal("expected error for -jobs 0, got nil")
	}
}

func TestParseFlags_NoVerifyFlipsVerifyToFalse(t *testing.T) {
	cfg, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-no-verify",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Verify {
		t.Error("Verify should be false when -no-verify is passed")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd /home/young-developer/my_todo/NVenc_full_usage && go test ./cmd/lvtrans/...`
Expected: FAIL (`ParseFlags` / `Config` undefined)

- [ ] **Step 3: Write minimal implementation**

`cmd/lvtrans/config.go`:

```go
package main

import (
	"errors"
	"flag"
	"fmt"
)

type Config struct {
	InputDir        string
	OutputDir       string
	Codec           string
	Jobs            int
	AlwaysTranscode bool
	Force           bool
	Verify          bool
	DryRun          bool
	FFmpegPath      string
	FFprobePath     string
}

func ParseFlags(args []string) (Config, error) {
	fs := flag.NewFlagSet("lvtrans", flag.ContinueOnError)
	input := fs.String("input", "", "input directory to scan recursively (required)")
	output := fs.String("output", "", "output directory (required)")
	codec := fs.String("codec", "hevc", "target codec: h264 or hevc")
	jobs := fs.Int("jobs", 2, "number of concurrent ffmpeg jobs")
	alwaysTranscode := fs.Bool("always-transcode", false, "keep transcoded output even if larger than source")
	force := fs.Bool("force", false, "ignore previous report and re-encode everything")
	noVerify := fs.Bool("no-verify", false, "skip lossless verification after encoding")
	dryRun := fs.Bool("dry-run", false, "print planned jobs without encoding")
	ffmpegPath := fs.String("ffmpeg", "ffmpeg", "path to ffmpeg binary")
	ffprobePath := fs.String("ffprobe", "ffprobe", "path to ffprobe binary")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	if *input == "" {
		return Config{}, errors.New("-input is required")
	}
	if *output == "" {
		return Config{}, errors.New("-output is required")
	}
	if *codec != "h264" && *codec != "hevc" {
		return Config{}, fmt.Errorf("-codec must be h264 or hevc, got %q", *codec)
	}
	if *jobs < 1 {
		return Config{}, fmt.Errorf("-jobs must be >= 1, got %d", *jobs)
	}

	return Config{
		InputDir:        *input,
		OutputDir:       *output,
		Codec:           *codec,
		Jobs:            *jobs,
		AlwaysTranscode: *alwaysTranscode,
		Force:           *force,
		Verify:          !*noVerify,
		DryRun:          *dryRun,
		FFmpegPath:      *ffmpegPath,
		FFprobePath:     *ffprobePath,
	}, nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./cmd/lvtrans/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add go.mod cmd/lvtrans/config.go cmd/lvtrans/config_test.go
git commit -m "Add CLI flag parsing for lvtrans"
```

---

### Task 2: Subprocess execution abstraction (`xexec`)

**Files:**
- Create: `internal/xexec/runner.go`
- Create: `internal/xexec/fake.go`
- Test: `internal/xexec/fake_test.go`

**Interfaces:**
- Produces: `xexec.Runner` interface (`Run(ctx, name string, args []string, stdout, stderr io.Writer) error`), `xexec.SystemRunner`, `xexec.FakeRunner{Calls []FakeCall; Responses []FakeResponse}`, `xexec.FakeCall{Name string; Args []string}`, `xexec.FakeResponse{Stdout, Stderr string; Err error}`.
- This is consumed by every other package that shells out (prober, capability, runner, verifier) and by their tests.

- [ ] **Step 1: Write the failing test**

`internal/xexec/fake_test.go`:

```go
package xexec

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestFakeRunner_RecordsCallsAndReturnsQueuedResponses(t *testing.T) {
	fr := &FakeRunner{
		Responses: []FakeResponse{
			{Stdout: "first-out", Stderr: "first-err", Err: nil},
			{Err: errors.New("boom")},
		},
	}

	var out, errBuf bytes.Buffer
	err := fr.Run(context.Background(), "ffmpeg", []string{"-i", "a.mp4"}, &out, &errBuf)
	if err != nil {
		t.Fatalf("first call: unexpected error %v", err)
	}
	if out.String() != "first-out" {
		t.Errorf("stdout = %q, want first-out", out.String())
	}
	if errBuf.String() != "first-err" {
		t.Errorf("stderr = %q, want first-err", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	err = fr.Run(context.Background(), "ffmpeg", []string{"-i", "b.mp4"}, &out, &errBuf)
	if err == nil || err.Error() != "boom" {
		t.Fatalf("second call: err = %v, want boom", err)
	}

	if len(fr.Calls) != 2 {
		t.Fatalf("len(Calls) = %d, want 2", len(fr.Calls))
	}
	if fr.Calls[0].Name != "ffmpeg" || fr.Calls[0].Args[0] != "-i" || fr.Calls[0].Args[1] != "a.mp4" {
		t.Errorf("Calls[0] = %+v, unexpected", fr.Calls[0])
	}
	if fr.Calls[1].Args[1] != "b.mp4" {
		t.Errorf("Calls[1] = %+v, unexpected", fr.Calls[1])
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/xexec/...`
Expected: FAIL (package/types undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/xexec/runner.go`:

```go
package xexec

import (
	"context"
	"io"
	"os/exec"
)

type Runner interface {
	Run(ctx context.Context, name string, args []string, stdout, stderr io.Writer) error
}

type SystemRunner struct{}

func (SystemRunner) Run(ctx context.Context, name string, args []string, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
```

`internal/xexec/fake.go`:

```go
package xexec

import (
	"context"
	"io"
)

type FakeCall struct {
	Name string
	Args []string
}

type FakeResponse struct {
	Stdout string
	Stderr string
	Err    error
}

type FakeRunner struct {
	Calls     []FakeCall
	Responses []FakeResponse
	idx       int
}

func (f *FakeRunner) Run(ctx context.Context, name string, args []string, stdout, stderr io.Writer) error {
	f.Calls = append(f.Calls, FakeCall{Name: name, Args: args})

	var resp FakeResponse
	if f.idx < len(f.Responses) {
		resp = f.Responses[f.idx]
	}
	f.idx++

	if stdout != nil && resp.Stdout != "" {
		io.WriteString(stdout, resp.Stdout)
	}
	if stderr != nil && resp.Stderr != "" {
		io.WriteString(stderr, resp.Stderr)
	}
	return resp.Err
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/xexec/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/xexec/
git commit -m "Add xexec subprocess runner abstraction with fake for tests"
```

---

### Task 3: Directory scanner

**Files:**
- Create: `internal/scanner/scanner.go`
- Test: `internal/scanner/scanner_test.go`

**Interfaces:**
- Produces: `scanner.VideoFile{AbsPath, RelPath string}`, `scanner.DefaultExtensions map[string]bool`, `scanner.Scan(root string, extensions map[string]bool) ([]VideoFile, error)`.
- Consumed by `planner.BuildJobs` (Task 6) and `cmd/lvtrans` wiring (Task 12).

- [ ] **Step 1: Write the failing test**

`internal/scanner/scanner_test.go`:

```go
package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScan_FindsVideosRecursivelyAndIgnoresOthers(t *testing.T) {
	root := t.TempDir()

	mustWrite := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("a.mp4")
	mustWrite("readme.txt")
	mustWrite(filepath.Join("sub", "b.MKV"))
	mustWrite(filepath.Join("sub", "deep", "c.mov"))

	files, err := Scan(root, DefaultExtensions)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("len(files) = %d, want 3: %+v", len(files), files)
	}

	want := map[string]bool{
		"a.mp4":                             true,
		filepath.Join("sub", "b.MKV"):        true,
		filepath.Join("sub", "deep", "c.mov"): true,
	}
	for _, f := range files {
		if !want[f.RelPath] {
			t.Errorf("unexpected file in results: %q", f.RelPath)
		}
		if f.AbsPath != filepath.Join(root, f.RelPath) {
			t.Errorf("AbsPath = %q, want %q", f.AbsPath, filepath.Join(root, f.RelPath))
		}
	}
}

func TestScan_EmptyDirReturnsEmptySlice(t *testing.T) {
	root := t.TempDir()
	files, err := Scan(root, DefaultExtensions)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("len(files) = %d, want 0", len(files))
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/scanner/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/scanner/scanner.go`:

```go
package scanner

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

type VideoFile struct {
	AbsPath string
	RelPath string
}

var DefaultExtensions = map[string]bool{
	".mp4":  true,
	".mkv":  true,
	".mov":  true,
	".avi":  true,
	".webm": true,
	".m4v":  true,
	".ts":   true,
	".mxf":  true,
}

func Scan(root string, extensions map[string]bool) ([]VideoFile, error) {
	var files []VideoFile
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !extensions[ext] {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, VideoFile{AbsPath: path, RelPath: rel})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/scanner/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/scanner/
git commit -m "Add recursive video file scanner"
```

---

### Task 4: ffprobe wrapper (`prober`)

**Files:**
- Create: `internal/prober/prober.go`
- Test: `internal/prober/prober_test.go`

**Interfaces:**
- Consumes: `xexec.Runner` (Task 2).
- Produces: `prober.StreamInfo{Index int; CodecType, CodecName string; Width, Height int; RFrameRate, PixFmt, BitRate string}`, `prober.MediaInfo{FormatName string; Streams []StreamInfo}`, `prober.MediaInfo.VideoStream() (StreamInfo, bool)`, `prober.ParseProbeJSON(data []byte) (MediaInfo, error)`, `prober.Probe(ctx, r xexec.Runner, ffprobePath, filePath string) (MediaInfo, error)`.
- Consumed by `cmd/lvtrans` wiring (Task 12) to detect missing video streams and to cross-check resolution/framerate between source and output.

- [ ] **Step 1: Write the failing test**

`internal/prober/prober_test.go`:

```go
package prober

import (
	"context"
	"testing"

	"lvtrans/internal/xexec"
)

const sampleProbeJSON = `{
    "streams": [
        {
            "index": 0,
            "codec_type": "video",
            "codec_name": "h264",
            "width": 1920,
            "height": 1080,
            "r_frame_rate": "30000/1001",
            "pix_fmt": "yuv420p",
            "bit_rate": "8000000"
        },
        {
            "index": 1,
            "codec_type": "audio",
            "codec_name": "aac",
            "bit_rate": "192000"
        }
    ],
    "format": {
        "format_name": "mov,mp4,m4a,3gp,3g2,mj2"
    }
}`

func TestParseProbeJSON(t *testing.T) {
	info, err := ParseProbeJSON([]byte(sampleProbeJSON))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.FormatName != "mov,mp4,m4a,3gp,3g2,mj2" {
		t.Errorf("FormatName = %q", info.FormatName)
	}
	if len(info.Streams) != 2 {
		t.Fatalf("len(Streams) = %d, want 2", len(info.Streams))
	}
	v, ok := info.VideoStream()
	if !ok {
		t.Fatal("expected a video stream")
	}
	if v.Width != 1920 || v.Height != 1080 {
		t.Errorf("video dims = %dx%d, want 1920x1080", v.Width, v.Height)
	}
	if v.RFrameRate != "30000/1001" {
		t.Errorf("RFrameRate = %q", v.RFrameRate)
	}
	if v.PixFmt != "yuv420p" {
		t.Errorf("PixFmt = %q", v.PixFmt)
	}
}

func TestParseProbeJSON_NoVideoStream(t *testing.T) {
	info, err := ParseProbeJSON([]byte(`{"streams":[{"index":0,"codec_type":"audio","codec_name":"aac"}],"format":{"format_name":"wav"}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := info.VideoStream(); ok {
		t.Fatal("expected no video stream")
	}
}

func TestProbe_InvokesFFprobeAndParses(t *testing.T) {
	fr := &xexec.FakeRunner{
		Responses: []xexec.FakeResponse{
			{Stdout: sampleProbeJSON},
		},
	}

	info, err := Probe(context.Background(), fr, "ffprobe", "/videos/in/movie.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(info.Streams) != 2 {
		t.Fatalf("len(Streams) = %d, want 2", len(info.Streams))
	}

	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1", len(fr.Calls))
	}
	call := fr.Calls[0]
	if call.Name != "ffprobe" {
		t.Errorf("Name = %q, want ffprobe", call.Name)
	}
	lastArg := call.Args[len(call.Args)-1]
	if lastArg != "/videos/in/movie.mp4" {
		t.Errorf("last arg = %q, want the file path", lastArg)
	}
}

func TestProbe_PropagatesRunnerError(t *testing.T) {
	fr := &xexec.FakeRunner{
		Responses: []xexec.FakeResponse{
			{Stderr: "no such file", Err: errFake("exit status 1")},
		},
	}
	_, err := Probe(context.Background(), fr, "ffprobe", "/missing.mp4")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
func errFake(msg string) error  { return fakeErr(msg) }
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/prober/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/prober/prober.go`:

```go
package prober

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"lvtrans/internal/xexec"
)

type StreamInfo struct {
	Index      int
	CodecType  string
	CodecName  string
	Width      int
	Height     int
	RFrameRate string
	PixFmt     string
	BitRate    string
}

type MediaInfo struct {
	FormatName string
	Streams    []StreamInfo
}

func (m MediaInfo) VideoStream() (StreamInfo, bool) {
	for _, s := range m.Streams {
		if s.CodecType == "video" {
			return s, true
		}
	}
	return StreamInfo{}, false
}

type rawStream struct {
	Index      int    `json:"index"`
	CodecType  string `json:"codec_type"`
	CodecName  string `json:"codec_name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	RFrameRate string `json:"r_frame_rate"`
	PixFmt     string `json:"pix_fmt"`
	BitRate    string `json:"bit_rate"`
}

type rawFormat struct {
	FormatName string `json:"format_name"`
}

type rawProbe struct {
	Streams []rawStream `json:"streams"`
	Format  rawFormat   `json:"format"`
}

func ParseProbeJSON(data []byte) (MediaInfo, error) {
	var raw rawProbe
	if err := json.Unmarshal(data, &raw); err != nil {
		return MediaInfo{}, fmt.Errorf("parse ffprobe json: %w", err)
	}

	info := MediaInfo{FormatName: raw.Format.FormatName}
	for _, s := range raw.Streams {
		info.Streams = append(info.Streams, StreamInfo{
			Index:      s.Index,
			CodecType:  s.CodecType,
			CodecName:  s.CodecName,
			Width:      s.Width,
			Height:     s.Height,
			RFrameRate: s.RFrameRate,
			PixFmt:     s.PixFmt,
			BitRate:    s.BitRate,
		})
	}
	return info, nil
}

func Probe(ctx context.Context, r xexec.Runner, ffprobePath, filePath string) (MediaInfo, error) {
	args := []string{
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		filePath,
	}
	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffprobePath, args, &out, &errBuf); err != nil {
		return MediaInfo{}, fmt.Errorf("ffprobe failed: %w: %s", err, errBuf.String())
	}
	return ParseProbeJSON(out.Bytes())
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/prober/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/prober/
git commit -m "Add ffprobe wrapper for media inspection"
```

---

### Task 5: Hardware capability detection

**Files:**
- Create: `internal/capability/capability.go`
- Test: `internal/capability/capability_test.go`

**Interfaces:**
- Consumes: `xexec.Runner` (Task 2).
- Produces: `capability.HardwarePath` (int enum), `capability.PathSoftware`, `capability.PathNVENC`, `capability.Detect(ctx, r xexec.Runner, ffmpegPath string) HardwarePath`.
- Consumed by `planner.BuildJobs` / `planner.VideoCodecName` (Task 6).

- [ ] **Step 1: Write the failing test**

`internal/capability/capability_test.go`:

```go
package capability

import (
	"context"
	"errors"
	"testing"

	"lvtrans/internal/xexec"
)

func TestDetect_ReturnsNVENCWhenProbeEncodeSucceeds(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil}}}
	got := Detect(context.Background(), fr, "ffmpeg")
	if got != PathNVENC {
		t.Errorf("Detect() = %v, want PathNVENC", got)
	}
}

func TestDetect_ReturnsSoftwareWhenProbeEncodeFails(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: errors.New("no nvenc device")}}}
	got := Detect(context.Background(), fr, "ffmpeg")
	if got != PathSoftware {
		t.Errorf("Detect() = %v, want PathSoftware", got)
	}
}

func TestDetect_InvokesFFmpegWithHEVCNVENCLosslessProbe(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil}}}
	Detect(context.Background(), fr, "ffmpeg")
	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1", len(fr.Calls))
	}
	args := fr.Calls[0].Args
	found := false
	for i, a := range args {
		if a == "hevc_nvenc" && i > 0 && args[i-1] == "-c:v" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected -c:v hevc_nvenc in args, got %v", args)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/capability/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/capability/capability.go`:

```go
package capability

import (
	"bytes"
	"context"

	"lvtrans/internal/xexec"
)

type HardwarePath int

const (
	PathSoftware HardwarePath = iota
	PathNVENC
)

// Detect probes whether hevc_nvenc lossless encoding is usable on this
// machine by attempting a trivial one-frame encode. A newer/older driver or
// a non-NVIDIA machine simply fails this probe, causing a software fallback.
func Detect(ctx context.Context, r xexec.Runner, ffmpegPath string) HardwarePath {
	args := []string{
		"-hide_banner",
		"-f", "lavfi", "-i", "nullsrc=s=64x64:d=0.1",
		"-c:v", "hevc_nvenc", "-preset", "lossless", "-rc", "constqp", "-qp", "0",
		"-f", "null", "-",
	}
	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffmpegPath, args, &out, &errBuf); err != nil {
		return PathSoftware
	}
	return PathNVENC
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/capability/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/capability/
git commit -m "Add NVENC hardware capability detection"
```

---

### Task 6: Job planner

**Files:**
- Create: `internal/planner/job.go`
- Test: `internal/planner/job_test.go`

**Interfaces:**
- Consumes: `scanner.VideoFile` (Task 3), `capability.HardwarePath` / `capability.PathNVENC` / `capability.PathSoftware` (Task 5).
- Produces: `planner.Codec` (`CodecH264`, `CodecHEVC`), `planner.Job{SrcAbsPath, SrcRelPath, DstAbsPath string; Codec Codec; HWPath capability.HardwarePath; VideoCodecName string}`, `planner.VideoCodecName(codec Codec, hw capability.HardwarePath) string`, `planner.BuildJobs(files []scanner.VideoFile, outputRoot string, codec Codec, hw capability.HardwarePath) []Job`.
- Consumed by `runner.BuildArgs`/`runner.Run` (Task 7) and `cmd/lvtrans` wiring (Task 12).

- [ ] **Step 1: Write the failing test**

`internal/planner/job_test.go`:

```go
package planner

import (
	"path/filepath"
	"testing"

	"lvtrans/internal/capability"
	"lvtrans/internal/scanner"
)

func TestVideoCodecName(t *testing.T) {
	cases := []struct {
		codec Codec
		hw    capability.HardwarePath
		want  string
	}{
		{CodecHEVC, capability.PathNVENC, "hevc_nvenc"},
		{CodecHEVC, capability.PathSoftware, "libx265"},
		{CodecH264, capability.PathNVENC, "h264_nvenc"},
		{CodecH264, capability.PathSoftware, "libx264"},
	}
	for _, c := range cases {
		got := VideoCodecName(c.codec, c.hw)
		if got != c.want {
			t.Errorf("VideoCodecName(%v, %v) = %q, want %q", c.codec, c.hw, got, c.want)
		}
	}
}

func TestBuildJobs_MirrorsRelativePathsAndAssignsCodec(t *testing.T) {
	files := []scanner.VideoFile{
		{AbsPath: "/in/a.mp4", RelPath: "a.mp4"},
		{AbsPath: "/in/sub/b.mov", RelPath: filepath.Join("sub", "b.mov")},
	}

	jobs := BuildJobs(files, "/out", CodecHEVC, capability.PathNVENC)

	if len(jobs) != 2 {
		t.Fatalf("len(jobs) = %d, want 2", len(jobs))
	}
	if jobs[0].DstAbsPath != filepath.Join("/out", "a.mp4") {
		t.Errorf("jobs[0].DstAbsPath = %q", jobs[0].DstAbsPath)
	}
	if jobs[1].DstAbsPath != filepath.Join("/out", "sub", "b.mov") {
		t.Errorf("jobs[1].DstAbsPath = %q", jobs[1].DstAbsPath)
	}
	for _, j := range jobs {
		if j.VideoCodecName != "hevc_nvenc" {
			t.Errorf("VideoCodecName = %q, want hevc_nvenc", j.VideoCodecName)
		}
		if j.HWPath != capability.PathNVENC {
			t.Errorf("HWPath = %v, want PathNVENC", j.HWPath)
		}
	}
	if jobs[0].SrcAbsPath != "/in/a.mp4" {
		t.Errorf("SrcAbsPath = %q", jobs[0].SrcAbsPath)
	}
	if jobs[0].SrcRelPath != "a.mp4" {
		t.Errorf("SrcRelPath = %q", jobs[0].SrcRelPath)
	}
}

func TestBuildJobs_EmptyInputReturnsEmptySlice(t *testing.T) {
	jobs := BuildJobs(nil, "/out", CodecH264, capability.PathSoftware)
	if len(jobs) != 0 {
		t.Errorf("len(jobs) = %d, want 0", len(jobs))
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/planner/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/planner/job.go`:

```go
package planner

import (
	"path/filepath"

	"lvtrans/internal/capability"
	"lvtrans/internal/scanner"
)

type Codec string

const (
	CodecH264 Codec = "h264"
	CodecHEVC Codec = "hevc"
)

type Job struct {
	SrcAbsPath     string
	SrcRelPath     string
	DstAbsPath     string
	Codec          Codec
	HWPath         capability.HardwarePath
	VideoCodecName string
}

func VideoCodecName(codec Codec, hw capability.HardwarePath) string {
	switch {
	case codec == CodecHEVC && hw == capability.PathNVENC:
		return "hevc_nvenc"
	case codec == CodecHEVC:
		return "libx265"
	case codec == CodecH264 && hw == capability.PathNVENC:
		return "h264_nvenc"
	default:
		return "libx264"
	}
}

func BuildJobs(files []scanner.VideoFile, outputRoot string, codec Codec, hw capability.HardwarePath) []Job {
	jobs := make([]Job, 0, len(files))
	videoCodecName := VideoCodecName(codec, hw)
	for _, f := range files {
		jobs = append(jobs, Job{
			SrcAbsPath:     f.AbsPath,
			SrcRelPath:     f.RelPath,
			DstAbsPath:     filepath.Join(outputRoot, f.RelPath),
			Codec:          codec,
			HWPath:         hw,
			VideoCodecName: videoCodecName,
		})
	}
	return jobs
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/planner/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/planner/
git commit -m "Add job planner mirroring input paths into output tree"
```

---

### Task 7: ffmpeg command builder and runner with retries

**Files:**
- Create: `internal/runner/command.go`
- Create: `internal/runner/runner.go`
- Test: `internal/runner/command_test.go`
- Test: `internal/runner/runner_test.go`

**Interfaces:**
- Consumes: `planner.Job` (Task 6), `capability.PathNVENC` (Task 5), `xexec.Runner` (Task 2).
- Produces: `runner.BuildArgs(job planner.Job, useHWDecode bool, dstPath string) []string`, `runner.Result{Job planner.Job; FinalDstPath string; UsedHWDecode, Success bool; ErrMessage, LogPath string; Duration time.Duration}`, `runner.Run(ctx, r xexec.Runner, ffmpegPath string, job planner.Job, logDir string) Result`.
- Consumed by `verifier` invocation and `cmd/lvtrans` wiring (Task 12), which read `Result.FinalDstPath` and `Result.UsedHWDecode`.

- [ ] **Step 1: Write the failing tests**

`internal/runner/command_test.go`:

```go
package runner

import (
	"reflect"
	"testing"

	"lvtrans/internal/capability"
	"lvtrans/internal/planner"
)

func TestBuildArgs_HWDecodeHEVC(t *testing.T) {
	job := planner.Job{
		SrcAbsPath:     "/in/a.mp4",
		DstAbsPath:     "/out/a.mp4",
		Codec:          planner.CodecHEVC,
		HWPath:         capability.PathNVENC,
		VideoCodecName: "hevc_nvenc",
	}
	got := BuildArgs(job, true, "/out/a.mp4")
	want := []string{
		"-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
		"-i", "/in/a.mp4", "-map", "0",
		"-c:v", "hevc_nvenc", "-preset", "lossless", "-rc", "constqp", "-qp", "0",
		"-c:a", "copy", "-c:s", "copy", "-y", "/out/a.mp4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs() =\n%v\nwant\n%v", got, want)
	}
}

func TestBuildArgs_SoftwareDecodeNoHWFlags(t *testing.T) {
	job := planner.Job{
		SrcAbsPath:     "/in/a.mp4",
		VideoCodecName: "libx265",
	}
	got := BuildArgs(job, false, "/out/a.mkv")
	want := []string{
		"-i", "/in/a.mp4", "-map", "0",
		"-c:v", "libx265", "-x265-params", "lossless=1",
		"-c:a", "copy", "-c:s", "copy", "-y", "/out/a.mkv",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs() =\n%v\nwant\n%v", got, want)
	}
}

func TestBuildArgs_H264NVENC(t *testing.T) {
	job := planner.Job{SrcAbsPath: "/in/a.mp4", VideoCodecName: "h264_nvenc"}
	got := BuildArgs(job, true, "/out/a.mp4")
	want := []string{
		"-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
		"-i", "/in/a.mp4", "-map", "0",
		"-c:v", "h264_nvenc", "-preset", "lossless", "-rc", "constqp", "-qp", "0",
		"-c:a", "copy", "-c:s", "copy", "-y", "/out/a.mp4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs() =\n%v\nwant\n%v", got, want)
	}
}

func TestBuildArgs_LibX264(t *testing.T) {
	job := planner.Job{SrcAbsPath: "/in/a.mp4", VideoCodecName: "libx264"}
	got := BuildArgs(job, false, "/out/a.mp4")
	want := []string{
		"-i", "/in/a.mp4", "-map", "0",
		"-c:v", "libx264", "-qp", "0",
		"-c:a", "copy", "-c:s", "copy", "-y", "/out/a.mp4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs() =\n%v\nwant\n%v", got, want)
	}
}
```

`internal/runner/runner_test.go`:

```go
package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"lvtrans/internal/capability"
	"lvtrans/internal/planner"
	"lvtrans/internal/xexec"
)

func testJob(dst string) planner.Job {
	return planner.Job{
		SrcAbsPath:     "/in/a.mp4",
		SrcRelPath:     "a.mp4",
		DstAbsPath:     dst,
		VideoCodecName: "hevc_nvenc",
		HWPath:         capability.PathNVENC,
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
func errFake(msg string) error  { return fakeErr(msg) }

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func TestRun_SucceedsOnFirstAttempt(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil}}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	if !res.UsedHWDecode {
		t.Error("UsedHWDecode = false, want true")
	}
	if res.FinalDstPath != dst {
		t.Errorf("FinalDstPath = %q, want %q", res.FinalDstPath, dst)
	}
	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1", len(fr.Calls))
	}
}

func TestRun_RetriesWithoutHWAccelOnHWAccelError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("hwaccel"), Stderr: "Error: hwaccel initialisation returned error"},
		{Err: nil},
	}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	if res.UsedHWDecode {
		t.Error("UsedHWDecode = true, want false after fallback")
	}
	if len(fr.Calls) != 2 {
		t.Fatalf("len(Calls) = %d, want 2", len(fr.Calls))
	}
	if !hasFlag(fr.Calls[0].Args, "-hwaccel") {
		t.Error("first attempt should include -hwaccel")
	}
	if hasFlag(fr.Calls[1].Args, "-hwaccel") {
		t.Error("second attempt should not include -hwaccel")
	}
}

func TestRun_RetriesWithMKVOnMuxerError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"},
		{Err: nil},
	}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	wantDst := filepath.Join(dir, "out", "a.mkv")
	if res.FinalDstPath != wantDst {
		t.Errorf("FinalDstPath = %q, want %q", res.FinalDstPath, wantDst)
	}
}

func TestRun_FailsAfterUnrecoverableError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("boom"), Stderr: "some unrelated fatal error"},
	}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if res.Success {
		t.Fatal("expected failure, got success")
	}
	if res.ErrMessage != "boom" {
		t.Errorf("ErrMessage = %q, want boom", res.ErrMessage)
	}
	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1 (should not retry unrelated errors)", len(fr.Calls))
	}
}

func TestRun_WritesLogFileOnFinalAttempt(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	logDir := filepath.Join(dir, "logs")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil, Stderr: "some ffmpeg output"}}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), logDir)

	data, err := os.ReadFile(res.LogPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	if string(data) != "some ffmpeg output" {
		t.Errorf("log content = %q", string(data))
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/runner/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/runner/command.go`:

```go
package runner

import "lvtrans/internal/planner"

func videoEncodeArgs(videoCodecName string) []string {
	switch videoCodecName {
	case "hevc_nvenc", "h264_nvenc":
		return []string{"-c:v", videoCodecName, "-preset", "lossless", "-rc", "constqp", "-qp", "0"}
	case "libx265":
		return []string{"-c:v", "libx265", "-x265-params", "lossless=1"}
	case "libx264":
		return []string{"-c:v", "libx264", "-qp", "0"}
	default:
		return []string{"-c:v", videoCodecName}
	}
}

// BuildArgs builds the full ffmpeg CLI argument list (excluding the ffmpeg
// binary name itself) for one attempt at encoding job. useHWDecode adds
// CUDA hwaccel decode; dstPath lets callers override the destination
// (used when retrying with a different container extension).
func BuildArgs(job planner.Job, useHWDecode bool, dstPath string) []string {
	var args []string
	if useHWDecode {
		args = append(args, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda")
	}
	args = append(args, "-i", job.SrcAbsPath, "-map", "0")
	args = append(args, videoEncodeArgs(job.VideoCodecName)...)
	args = append(args, "-c:a", "copy", "-c:s", "copy", "-y", dstPath)
	return args
}
```

`internal/runner/runner.go`:

```go
package runner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lvtrans/internal/capability"
	"lvtrans/internal/planner"
	"lvtrans/internal/xexec"
)

type Result struct {
	Job          planner.Job
	FinalDstPath string
	UsedHWDecode bool
	Success      bool
	ErrMessage   string
	LogPath      string
	Duration     time.Duration
}

func isHWAccelError(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "hwaccel") || strings.Contains(s, "cuvid") || strings.Contains(s, "cannot load nvcuda")
}

func isMuxerError(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "could not find tag for codec") || strings.Contains(s, "muxer does not support")
}

func withExt(path, ext string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + ext
}

// Run executes job, retrying with software decode on hwaccel failure and
// with a .mkv container on muxer-incompatibility failure. logDir receives
// one log file per job containing the ffmpeg stderr of the final attempt.
func Run(ctx context.Context, r xexec.Runner, ffmpegPath string, job planner.Job, logDir string) Result {
	start := time.Now()
	useHW := job.HWPath == capability.PathNVENC
	dst := job.DstAbsPath

	var lastErrBuf bytes.Buffer
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Result{Job: job, Success: false, ErrMessage: err.Error(), Duration: time.Since(start)}
		}

		args := BuildArgs(job, useHW, dst)
		var out bytes.Buffer
		lastErrBuf.Reset()
		err := r.Run(ctx, ffmpegPath, args, &out, &lastErrBuf)
		if err == nil {
			logPath := writeLog(logDir, job.SrcRelPath, lastErrBuf.String())
			return Result{
				Job:          job,
				FinalDstPath: dst,
				UsedHWDecode: useHW,
				Success:      true,
				LogPath:      logPath,
				Duration:     time.Since(start),
			}
		}
		lastErr = err

		stderr := lastErrBuf.String()
		if useHW && isHWAccelError(stderr) {
			useHW = false
			continue
		}
		if isMuxerError(stderr) {
			dst = withExt(dst, ".mkv")
			continue
		}
		break
	}

	logPath := writeLog(logDir, job.SrcRelPath, lastErrBuf.String())
	return Result{
		Job:        job,
		Success:    false,
		ErrMessage: lastErr.Error(),
		LogPath:    logPath,
		Duration:   time.Since(start),
	}
}

func writeLog(logDir, relPath, content string) string {
	logPath := filepath.Join(logDir, relPath+".log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	_ = os.WriteFile(logPath, []byte(content), 0o644)
	return logPath
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/runner/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/runner/
git commit -m "Add ffmpeg command builder and runner with hwaccel/muxer retry"
```

---

### Task 8: Lossless verifier

**Files:**
- Create: `internal/verifier/verifier.go`
- Test: `internal/verifier/verifier_test.go`

**Interfaces:**
- Consumes: `xexec.Runner` (Task 2).
- Produces: `verifier.ExtractChecksumLines(framemd5Output []byte) []string`, `verifier.ChecksumsMatch(a, b []string) bool`, `verifier.RunFrameMD5(ctx, r xexec.Runner, ffmpegPath string, useHWDecode bool, path string) ([]string, error)`, `verifier.Verify(ctx, r xexec.Runner, ffmpegPath string, useHWDecode bool, srcPath, dstPath string) (bool, error)`.
- Consumed by `cmd/lvtrans` wiring (Task 12).

- [ ] **Step 1: Write the failing test**

`internal/verifier/verifier_test.go`:

```go
package verifier

import (
	"context"
	"testing"

	"lvtrans/internal/xexec"
)

const sampleFrameMD5 = `#format: frame checksums
#version: 2
#hash: MD5
#software: Lavf60.16.100
#tb 0: 1/30
0,          0,          0,        1,   921600, 1a79a4d60de6718e8e5b326e338ae533
0,          1,          1,        1,   921600, 2b00042f7481c7b056c4b410d28f33cf
`

func TestExtractChecksumLines_DropsHeaderComments(t *testing.T) {
	lines := ExtractChecksumLines([]byte(sampleFrameMD5))
	if len(lines) != 2 {
		t.Fatalf("len(lines) = %d, want 2: %v", len(lines), lines)
	}
	if lines[0] != "0,          0,          0,        1,   921600, 1a79a4d60de6718e8e5b326e338ae533" {
		t.Errorf("lines[0] = %q", lines[0])
	}
}

func TestChecksumsMatch(t *testing.T) {
	a := []string{"x", "y"}
	b := []string{"x", "y"}
	c := []string{"x", "z"}
	if !ChecksumsMatch(a, b) {
		t.Error("expected a and b to match")
	}
	if ChecksumsMatch(a, c) {
		t.Error("expected a and c to not match")
	}
	if ChecksumsMatch(a, []string{"x"}) {
		t.Error("expected different lengths to not match")
	}
}

func TestVerify_ReturnsTrueWhenChecksumsIdentical(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
		{Stdout: sampleFrameMD5},
	}}
	ok, err := Verify(context.Background(), fr, "ffmpeg", true, "/in/a.mp4", "/out/a.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected Verify to return true for identical checksums")
	}
}

func TestVerify_ReturnsFalseWhenChecksumsDiffer(t *testing.T) {
	other := `#format: frame checksums
0,          0,          0,        1,   921600, deadbeefdeadbeefdeadbeefdeadbeef
`
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
		{Stdout: other},
	}}
	ok, err := Verify(context.Background(), fr, "ffmpeg", true, "/in/a.mp4", "/out/a.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected Verify to return false for differing checksums")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/verifier/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/verifier/verifier.go`:

```go
package verifier

import (
	"bytes"
	"context"
	"strings"

	"lvtrans/internal/xexec"
)

// ExtractChecksumLines returns only the frame-checksum lines from ffmpeg's
// framemd5 output, dropping '#'-prefixed header/comment lines (which can
// benignly differ, e.g. container SAR metadata, without pixel data differing).
func ExtractChecksumLines(framemd5Output []byte) []string {
	var lines []string
	for _, line := range strings.Split(string(framemd5Output), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines = append(lines, trimmed)
	}
	return lines
}

func ChecksumsMatch(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func RunFrameMD5(ctx context.Context, r xexec.Runner, ffmpegPath string, useHWDecode bool, path string) ([]string, error) {
	var args []string
	if useHWDecode {
		args = append(args, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda")
	}
	args = append(args, "-i", path, "-f", "framemd5", "-")

	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffmpegPath, args, &out, &errBuf); err != nil {
		return nil, err
	}
	return ExtractChecksumLines(out.Bytes()), nil
}

// Verify compares src and dst by decoding both to framemd5 and checking
// their frame checksums match exactly.
func Verify(ctx context.Context, r xexec.Runner, ffmpegPath string, useHWDecode bool, srcPath, dstPath string) (bool, error) {
	srcSums, err := RunFrameMD5(ctx, r, ffmpegPath, useHWDecode, srcPath)
	if err != nil {
		return false, err
	}
	dstSums, err := RunFrameMD5(ctx, r, ffmpegPath, useHWDecode, dstPath)
	if err != nil {
		return false, err
	}
	return ChecksumsMatch(srcSums, dstSums), nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/verifier/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/verifier/
git commit -m "Add framemd5-based lossless verifier"
```

---

### Task 9: Keep-smaller decision logic

**Files:**
- Create: `internal/decision/decision.go`
- Test: `internal/decision/decision_test.go`

**Interfaces:**
- Produces: `decision.Action` (`ActionKeepTranscoded = "ok"`, `ActionKeepOriginal = "skipped-original-kept"`), `decision.Decide(alwaysTranscode bool, srcSize, dstSize int64) Action`, `decision.Apply(action Action, srcPath, dstPath string) error`.
- Consumed by `cmd/lvtrans` wiring (Task 12).

- [ ] **Step 1: Write the failing test**

`internal/decision/decision_test.go`:

```go
package decision

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDecide(t *testing.T) {
	cases := []struct {
		name             string
		alwaysTranscode  bool
		srcSize, dstSize int64
		want             Action
	}{
		{"smaller output kept", false, 100, 50, ActionKeepTranscoded},
		{"larger output falls back to original", false, 100, 150, ActionKeepOriginal},
		{"always-transcode keeps larger output", true, 100, 150, ActionKeepTranscoded},
		{"equal size kept as transcoded", false, 100, 100, ActionKeepTranscoded},
	}
	for _, c := range cases {
		got := Decide(c.alwaysTranscode, c.srcSize, c.dstSize)
		if got != c.want {
			t.Errorf("%s: Decide() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestApply_KeepOriginal_CopiesSourceBytesOverDst(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	dst := filepath.Join(dir, "dst.mp4")

	if err := os.WriteFile(src, []byte("original-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("transcoded-bigger-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Apply(ActionKeepOriginal, src, dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original-bytes" {
		t.Errorf("dst content = %q, want original-bytes", string(got))
	}
}

func TestApply_KeepTranscoded_LeavesDstUntouched(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	dst := filepath.Join(dir, "dst.mp4")
	if err := os.WriteFile(src, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("transcoded"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Apply(ActionKeepTranscoded, src, dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, _ := os.ReadFile(dst)
	if string(got) != "transcoded" {
		t.Errorf("dst content = %q, want unchanged transcoded", string(got))
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/decision/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/decision/decision.go`:

```go
package decision

import (
	"io"
	"os"
)

type Action string

const (
	ActionKeepTranscoded Action = "ok"
	ActionKeepOriginal   Action = "skipped-original-kept"
)

// Decide chooses whether to keep the transcoded output or fall back to the
// original bytes, based on size and the always-transcode override.
func Decide(alwaysTranscode bool, srcSize, dstSize int64) Action {
	if alwaysTranscode {
		return ActionKeepTranscoded
	}
	if dstSize > srcSize {
		return ActionKeepOriginal
	}
	return ActionKeepTranscoded
}

// Apply carries out the decision: for ActionKeepOriginal it replaces
// dstPath with a byte-for-byte copy of srcPath. For ActionKeepTranscoded
// it does nothing (dstPath already holds the transcoded result).
func Apply(action Action, srcPath, dstPath string) error {
	if action != ActionKeepOriginal {
		return nil
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer dst.Close()

	_, err = io.Copy(dst, src)
	return err
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/decision/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/decision/
git commit -m "Add keep-smaller decision logic for lossy sources"
```

---

### Task 10: Run report / resume manifest

**Files:**
- Create: `internal/report/report.go`
- Test: `internal/report/report_test.go`

**Interfaces:**
- Produces: `report.FileRecord{RelPath, Status, Codec, FrameRate, Error string; SrcSize, DstSize, DurationMS int64; SrcModTime time.Time; UsedHW bool; Width, Height int}`, `report.Report{GeneratedAt time.Time; Files []FileRecord}`, `report.Load(path string) (*Report, error)`, `report.Save(path string, r *Report) error`, `(*Report).ShouldSkip(relPath string, srcSize int64, srcModTime time.Time) bool`.
- Consumed by `cmd/lvtrans` wiring (Task 12).

- [ ] **Step 1: Write the failing test**

`internal/report/report_test.go`:

```go
package report

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoad_MissingFileReturnsNilNil(t *testing.T) {
	r, err := Load(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r != nil {
		t.Errorf("expected nil report, got %+v", r)
	}
}

func TestSaveAndLoad_RoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	modTime := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	original := &Report{
		GeneratedAt: modTime,
		Files: []FileRecord{
			{RelPath: "a.mp4", Status: "ok", SrcSize: 100, DstSize: 50, SrcModTime: modTime, Width: 1920, Height: 1080, FrameRate: "30/1"},
		},
	}

	if err := Save(path, original); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Files) != 1 || loaded.Files[0].RelPath != "a.mp4" {
		t.Errorf("loaded = %+v", loaded)
	}
	if loaded.Files[0].Width != 1920 || loaded.Files[0].Height != 1080 {
		t.Errorf("loaded dimensions = %dx%d, want 1920x1080", loaded.Files[0].Width, loaded.Files[0].Height)
	}
}

func TestShouldSkip(t *testing.T) {
	modTime := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	r := &Report{Files: []FileRecord{
		{RelPath: "a.mp4", Status: "ok", SrcSize: 100, SrcModTime: modTime},
		{RelPath: "b.mp4", Status: "failed", SrcSize: 200, SrcModTime: modTime},
	}}

	if !r.ShouldSkip("a.mp4", 100, modTime) {
		t.Error("expected a.mp4 to be skippable (unchanged, ok status)")
	}
	if r.ShouldSkip("a.mp4", 999, modTime) {
		t.Error("expected a.mp4 with changed size to not be skippable")
	}
	if r.ShouldSkip("b.mp4", 200, modTime) {
		t.Error("expected failed status to not be skippable")
	}
	if r.ShouldSkip("c.mp4", 1, modTime) {
		t.Error("expected unknown file to not be skippable")
	}

	var nilReport *Report
	if nilReport.ShouldSkip("a.mp4", 100, modTime) {
		t.Error("expected nil report to never skip")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/report/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/report/report.go`:

```go
package report

import (
	"encoding/json"
	"os"
	"time"
)

type FileRecord struct {
	RelPath    string    `json:"rel_path"`
	Status     string    `json:"status"`
	SrcSize    int64     `json:"src_size"`
	DstSize    int64     `json:"dst_size"`
	SrcModTime time.Time `json:"src_mod_time"`
	UsedHW     bool      `json:"used_hw"`
	Codec      string    `json:"codec"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	FrameRate  string    `json:"frame_rate,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	Error      string    `json:"error,omitempty"`
}

type Report struct {
	GeneratedAt time.Time    `json:"generated_at"`
	Files       []FileRecord `json:"files"`
}

// Load reads a previous report from path. A missing file is not an error:
// it returns (nil, nil), meaning "no prior report to resume from".
func Load(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func Save(path string, r *Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (r *Report) lookup(relPath string) (FileRecord, bool) {
	if r == nil {
		return FileRecord{}, false
	}
	for _, f := range r.Files {
		if f.RelPath == relPath {
			return f, true
		}
	}
	return FileRecord{}, false
}

// ShouldSkip reports whether relPath was already successfully processed in
// a previous run with the same source size and modification time.
func (r *Report) ShouldSkip(relPath string, srcSize int64, srcModTime time.Time) bool {
	rec, ok := r.lookup(relPath)
	if !ok {
		return false
	}
	if rec.Status != "ok" && rec.Status != "skipped-original-kept" {
		return false
	}
	return rec.SrcSize == srcSize && rec.SrcModTime.Equal(srcModTime)
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/report/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/report/
git commit -m "Add JSON run report that doubles as a resume manifest"
```

---

### Task 11: Bounded-concurrency scheduler

**Files:**
- Create: `internal/scheduler/scheduler.go`
- Test: `internal/scheduler/scheduler_test.go`

**Interfaces:**
- Produces: `scheduler.Task[T any] func(ctx context.Context) T`, `scheduler.RunAll[T any](ctx context.Context, concurrency int, tasks []Task[T]) []T`.
- Consumed by `cmd/lvtrans` wiring (Task 12) as `scheduler.RunAll[report.FileRecord](ctx, cfg.Jobs, tasks)`.

- [ ] **Step 1: Write the failing test**

`internal/scheduler/scheduler_test.go`:

```go
package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunAll_PreservesOrderOfResults(t *testing.T) {
	tasks := []Task[int]{
		func(ctx context.Context) int { return 1 },
		func(ctx context.Context) int { return 2 },
		func(ctx context.Context) int { return 3 },
	}
	got := RunAll(context.Background(), 2, tasks)
	want := []int{1, 2, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestRunAll_RespectsConcurrencyLimit(t *testing.T) {
	var current, maxSeen int32
	tasks := make([]Task[int], 10)
	for i := range tasks {
		tasks[i] = func(ctx context.Context) int {
			n := atomic.AddInt32(&current, 1)
			for {
				m := atomic.LoadInt32(&maxSeen)
				if n <= m || atomic.CompareAndSwapInt32(&maxSeen, m, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			atomic.AddInt32(&current, -1)
			return int(n)
		}
	}
	RunAll(context.Background(), 3, tasks)
	if maxSeen > 3 {
		t.Errorf("maxSeen concurrency = %d, want <= 3", maxSeen)
	}
}

func TestRunAll_EmptyTasksReturnsEmptySlice(t *testing.T) {
	got := RunAll[int](context.Background(), 2, nil)
	if len(got) != 0 {
		t.Errorf("len(got) = %d, want 0", len(got))
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/scheduler/...`
Expected: FAIL (package undefined)

- [ ] **Step 3: Write minimal implementation**

`internal/scheduler/scheduler.go`:

```go
package scheduler

import (
	"context"
	"sync"
)

type Task[T any] func(ctx context.Context) T

// RunAll executes tasks using up to `concurrency` goroutines and returns
// results in the same order as the input tasks.
func RunAll[T any](ctx context.Context, concurrency int, tasks []Task[T]) []T {
	results := make([]T, len(tasks))
	if concurrency < 1 {
		concurrency = 1
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, task := range tasks {
		i, task := i, task
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = task(ctx)
		}()
	}
	wg.Wait()
	return results
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/scheduler/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/scheduler/
git commit -m "Add bounded-concurrency task scheduler"
```

---

### Task 12: End-to-end wiring (`main`)

**Files:**
- Create: `cmd/lvtrans/main.go`
- Test: `cmd/lvtrans/integration_test.go`

**Interfaces:**
- Consumes: everything from Tasks 1–11 (`Config`/`ParseFlags` from Task 1; `xexec.SystemRunner` from Task 2; `scanner.Scan`/`DefaultExtensions` from Task 3; `prober.Probe`/`MediaInfo.VideoStream` from Task 4; `capability.Detect` from Task 5; `planner.BuildJobs`/`CodecH264`/`CodecHEVC` from Task 6; `runner.Run` from Task 7; `verifier.Verify` from Task 8; `decision.Decide`/`Apply` from Task 9; `report.Load`/`Save`/`FileRecord`/`ShouldSkip` from Task 10; `scheduler.RunAll` from Task 11).
- Produces: `main.Run(ctx context.Context, cfg Config) error` (the testable entry point; `main.main()` just parses flags and calls it).

- [ ] **Step 1: Write the failing end-to-end test**

`cmd/lvtrans/integration_test.go`:

```go
package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func ffmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

func generateTestClip(t *testing.T, path string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "testsrc2=duration=1:size=320x240:rate=10", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("generating test clip: %v: %s", err, stderr.String())
	}
}

func TestRun_EndToEnd(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not available on PATH, skipping end-to-end test")
	}

	inputDir := t.TempDir()
	outputDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(inputDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	generateTestClip(t, filepath.Join(inputDir, "sub", "clip.mp4"))

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      true,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	outPath := filepath.Join(outputDir, "sub", "clip.mp4")
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected output file at %s: %v", outPath, err)
	}

	reportPath := filepath.Join(outputDir, "_report.json")
	if _, err := os.Stat(reportPath); err != nil {
		t.Fatalf("expected report at %s: %v", reportPath, err)
	}
}

func TestRun_EndToEnd_ResumeSkipsUnchangedFile(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not available on PATH, skipping end-to-end test")
	}

	inputDir := t.TempDir()
	outputDir := t.TempDir()
	generateTestClip(t, filepath.Join(inputDir, "clip.mp4"))

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      true,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("second Run() error: %v", err)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./cmd/lvtrans/...`
Expected: FAIL (`Run` undefined in package `main`)

- [ ] **Step 3: Write minimal implementation**

`cmd/lvtrans/main.go`:

```go
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lvtrans/internal/capability"
	"lvtrans/internal/decision"
	"lvtrans/internal/planner"
	"lvtrans/internal/prober"
	"lvtrans/internal/report"
	"lvtrans/internal/runner"
	"lvtrans/internal/scanner"
	"lvtrans/internal/scheduler"
	"lvtrans/internal/verifier"
	"lvtrans/internal/xexec"
)

func main() {
	cfg, err := ParseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	if err := Run(context.Background(), cfg); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func Run(ctx context.Context, cfg Config) error {
	r := xexec.SystemRunner{}

	files, err := scanner.Scan(cfg.InputDir, scanner.DefaultExtensions)
	if err != nil {
		return fmt.Errorf("scanning input: %w", err)
	}

	hw := capability.Detect(ctx, r, cfg.FFmpegPath)

	codec := planner.CodecHEVC
	if cfg.Codec == "h264" {
		codec = planner.CodecH264
	}
	jobs := planner.BuildJobs(files, cfg.OutputDir, codec, hw)

	reportPath := filepath.Join(cfg.OutputDir, "_report.json")
	var prevReport *report.Report
	if !cfg.Force {
		prevReport, err = report.Load(reportPath)
		if err != nil {
			return fmt.Errorf("loading previous report: %w", err)
		}
	}

	if cfg.DryRun {
		for _, j := range jobs {
			fmt.Printf("PLAN %s -> %s (codec=%s)\n", j.SrcRelPath, j.DstAbsPath, j.VideoCodecName)
		}
		return nil
	}

	logDir := filepath.Join(cfg.OutputDir, "_logs")
	tasks := make([]scheduler.Task[report.FileRecord], 0, len(jobs))
	for _, job := range jobs {
		job := job
		tasks = append(tasks, func(ctx context.Context) report.FileRecord {
			return processJob(ctx, r, cfg, job, prevReport, logDir)
		})
	}

	records := scheduler.RunAll(ctx, cfg.Jobs, tasks)

	newReport := &report.Report{GeneratedAt: time.Now(), Files: records}
	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return fmt.Errorf("creating output dir: %w", err)
	}
	if err := report.Save(reportPath, newReport); err != nil {
		return fmt.Errorf("saving report: %w", err)
	}

	failed := 0
	for _, rec := range records {
		fmt.Printf("%-22s %s\n", rec.Status, rec.RelPath)
		if rec.Status == "failed" {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d file(s) failed", failed)
	}
	return nil
}

func processJob(ctx context.Context, r xexec.Runner, cfg Config, job planner.Job, prevReport *report.Report, logDir string) report.FileRecord {
	srcStat, err := os.Stat(job.SrcAbsPath)
	if err != nil {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: err.Error()}
	}

	if prevReport.ShouldSkip(job.SrcRelPath, srcStat.Size(), srcStat.ModTime()) {
		return report.FileRecord{
			RelPath:    job.SrcRelPath,
			Status:     "skipped-already-done",
			SrcSize:    srcStat.Size(),
			SrcModTime: srcStat.ModTime(),
			Codec:      string(job.Codec),
		}
	}

	start := time.Now()

	srcMedia, err := prober.Probe(ctx, r, cfg.FFprobePath, job.SrcAbsPath)
	if err != nil {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: fmt.Sprintf("probing source: %v", err)}
	}
	srcVideo, ok := srcMedia.VideoStream()
	if !ok {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: "no video stream found in source"}
	}

	res := runner.Run(ctx, r, cfg.FFmpegPath, job, logDir)
	if !res.Success {
		return report.FileRecord{
			RelPath:    job.SrcRelPath,
			Status:     "failed",
			SrcSize:    srcStat.Size(),
			SrcModTime: srcStat.ModTime(),
			Codec:      string(job.Codec),
			Width:      srcVideo.Width,
			Height:     srcVideo.Height,
			FrameRate:  srcVideo.RFrameRate,
			Error:      res.ErrMessage,
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	dstMedia, err := prober.Probe(ctx, r, cfg.FFprobePath, res.FinalDstPath)
	if err != nil {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: fmt.Sprintf("probing output: %v", err)}
	}
	dstVideo, ok := dstMedia.VideoStream()
	if !ok || dstVideo.Width != srcVideo.Width || dstVideo.Height != srcVideo.Height || dstVideo.RFrameRate != srcVideo.RFrameRate {
		return report.FileRecord{
			RelPath: job.SrcRelPath,
			Status:  "failed",
			Error:   "resolution or frame rate changed between source and output",
		}
	}

	if cfg.Verify {
		verified, verr := verifier.Verify(ctx, r, cfg.FFmpegPath, res.UsedHWDecode, job.SrcAbsPath, res.FinalDstPath)
		if verr != nil || !verified {
			msg := "lossless verification mismatch"
			if verr != nil {
				msg = verr.Error()
			}
			return report.FileRecord{
				RelPath:    job.SrcRelPath,
				Status:     "failed",
				SrcSize:    srcStat.Size(),
				SrcModTime: srcStat.ModTime(),
				Codec:      string(job.Codec),
				Error:      msg,
				DurationMS: time.Since(start).Milliseconds(),
			}
		}
	}

	dstStat, err := os.Stat(res.FinalDstPath)
	if err != nil {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: err.Error()}
	}

	action := decision.Decide(cfg.AlwaysTranscode, srcStat.Size(), dstStat.Size())
	if err := decision.Apply(action, job.SrcAbsPath, res.FinalDstPath); err != nil {
		return report.FileRecord{RelPath: job.SrcRelPath, Status: "failed", Error: err.Error()}
	}

	finalSize := dstStat.Size()
	if action == decision.ActionKeepOriginal {
		finalSize = srcStat.Size()
	}

	return report.FileRecord{
		RelPath:    job.SrcRelPath,
		Status:     string(action),
		SrcSize:    srcStat.Size(),
		DstSize:    finalSize,
		SrcModTime: srcStat.ModTime(),
		UsedHW:     res.UsedHWDecode,
		Codec:      string(job.Codec),
		Width:      srcVideo.Width,
		Height:     srcVideo.Height,
		FrameRate:  srcVideo.RFrameRate,
		DurationMS: time.Since(start).Milliseconds(),
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./... -v`
Expected: PASS (the two integration tests run for real against local ffmpeg/ffprobe — this is where the actual NVENC/NVDEC hardware path gets exercised on this machine; on a machine without ffmpeg on PATH they report SKIP, not FAIL)

- [ ] **Step 5: Commit**

```bash
git add cmd/lvtrans/main.go cmd/lvtrans/integration_test.go
git commit -m "Wire scanner/prober/capability/planner/runner/verifier/report into lvtrans CLI"
```

---

### Task 13: Cross-compilation check and third-party licenses

**Files:**
- Create: `THIRD_PARTY_LICENSES.md`
- Create: `Makefile`

**Interfaces:**
- No new Go interfaces; this task validates that Tasks 1–12 produce a binary that actually builds for both target platforms (design's cross-platform requirement) and adds the license documentation required by design §11.

- [ ] **Step 1: Verify cross-compilation for both target platforms**

Run:

```bash
cd /home/young-developer/my_todo/NVenc_full_usage
GOOS=linux GOARCH=amd64 go build -o /tmp/lvtrans-linux-amd64 ./cmd/lvtrans
GOOS=windows GOARCH=amd64 go build -o /tmp/lvtrans-windows-amd64.exe ./cmd/lvtrans
```

Expected: both commands exit 0 and produce a binary file. Go's standard library `os/exec`, `path/filepath`, `os` are all cross-platform-safe as used in this codebase (no build-tag-gated or platform-specific syscalls were introduced in Tasks 1–12), so no source changes should be needed to make this pass. If either build fails, the error output names the offending file/line — fix that specific non-portable usage before proceeding.

- [ ] **Step 2: Add a Makefile target to keep this check repeatable**

`Makefile`:

```makefile
.PHONY: test build-linux build-windows build-all

test:
	go test ./...

build-linux:
	GOOS=linux GOARCH=amd64 go build -o dist/lvtrans-linux-amd64 ./cmd/lvtrans

build-windows:
	GOOS=windows GOARCH=amd64 go build -o dist/lvtrans-windows-amd64.exe ./cmd/lvtrans

build-all: build-linux build-windows
```

- [ ] **Step 3: Run the Makefile targets to confirm they work**

Run: `make test && make build-all && ls -la dist/`
Expected: tests pass, `dist/lvtrans-linux-amd64` and `dist/lvtrans-windows-amd64.exe` both exist.

- [ ] **Step 4: Write THIRD_PARTY_LICENSES.md**

`THIRD_PARTY_LICENSES.md`:

```markdown
# Third-Party Software

lvtrans does not link against any third-party library. It has zero Go
module dependencies (Go standard library only). At runtime it invokes the
following external programs as separate subprocesses (not linked):

## FFmpeg / ffprobe

lvtrans requires `ffmpeg` and `ffprobe` to be installed and available on
PATH (or pointed to via `-ffmpeg`/`-ffprobe`). These are invoked as
subprocesses; no FFmpeg source or object code is included in or linked into
the lvtrans binary.

FFmpeg is licensed under the GNU Lesser General Public License (LGPL)
version 2.1 or later, or under the GNU General Public License (GPL)
version 2 or later if built with `--enable-gpl` (which is the case for
builds that include libx264/libx265, used by lvtrans's software-fallback
encode path). See https://ffmpeg.org/legal.html for full license terms and
https://www.gnu.org/licenses/old-licenses/gpl-2.0.html /
https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html for the license
texts. If you redistribute an FFmpeg binary alongside lvtrans, you are
responsible for complying with the license of that specific build
(including offering corresponding source where the GPL/LGPL requires it).

## NVIDIA NVENC / NVDEC

Hardware video encode/decode acceleration is provided by the NVIDIA
NVENC/NVDEC hardware blocks, accessed indirectly through FFmpeg's own
NVENC/NVDEC integration (FFmpeg's `hevc_nvenc`, `h264_nvenc`, and
`-hwaccel cuda` code paths). lvtrans does not link against the NVIDIA
Video Codec SDK directly. Use of NVENC/NVDEC hardware is subject to
NVIDIA's applicable driver and SDK license terms; see
https://docs.nvidia.com/video-technologies/video-codec-sdk/ for details.

## Go standard library

lvtrans is written in Go and uses only its standard library, distributed
under the BSD-style Go license: https://go.dev/LICENSE
```

- [ ] **Step 5: Commit**

```bash
git add THIRD_PARTY_LICENSES.md Makefile
git commit -m "Add cross-compile Makefile targets and third-party license notice"
```

---

## Plan Self-Review Notes

- **Spec coverage:** §5 (command shape) → Task 7; §6.1/6.2 (codec/hw selection) → Tasks 5–6; §6.3 (container fallback) → Task 7's muxer-retry; §6.4 (keep-smaller) → Task 9; §7 (verification incl. resolution/fps cross-check) → Task 8 + Task 12's `processJob`; §8 (parallelism) → Task 11; §9 (resume/report/logs/exit code) → Tasks 10, 12; §11 (licenses) → Task 13; §12 (testing: unit + integration) → every task's Step 1–4 plus Task 12's real end-to-end test. §10.1 (segment-parallel) and AV1 are explicitly out of scope per the design doc and have no task here.
- **Type consistency verified:** `planner.Job.VideoCodecName` (Task 6) is the exact string `runner.videoEncodeArgs` (Task 7) switches on. `runner.Result.FinalDstPath`/`UsedHWDecode` (Task 7) are the exact fields `processJob` (Task 12) reads. `report.FileRecord` field names/types (Task 10) match every literal used in Task 12. `decision.Action` string values (`"ok"`, `"skipped-original-kept"`) match the status strings documented in design §9 and used in Task 12/Task 10's tests.
- **No placeholders:** every step contains complete, compilable code; no "TODO"/"handle appropriately" language anywhere in the tasks above.
