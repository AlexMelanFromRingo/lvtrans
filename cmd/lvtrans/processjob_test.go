package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"lvtrans/internal/capability"
	"lvtrans/internal/planner"
	"lvtrans/internal/report"
	"lvtrans/internal/xexec"
)

// These tests exercise processJob's own branching logic deterministically,
// using xexec.FakeRunner instead of real ffmpeg/ffprobe binaries. They cover
// exactly the code paths that end-to-end tests gated behind ffmpegAvailable()
// never run on a machine/CI without ffmpeg: probe failures, missing video
// stream, resolution/fps mismatch, verification failure, and the
// skip/resume chain.
//
// processJob calls (in order, per job, when not skipped):
//  1. prober.Probe on the source     -> 1 runner call (ffprobe)
//  2. runner.Run (ffmpeg encode)      -> 1+ runner calls (retries on
//     hwaccel/muxer errors, up to 3)
//  3. prober.Probe on the output      -> 1 runner call (ffprobe)
//  4. (if cfg.Verify) verifier.Verify -> 2 runner calls (framemd5 src, dst)
//
// FakeRunner.Responses is consumed strictly in call order, so each test
// queues exactly the responses matching its scenario's call sequence.

func probeJSON(width, height int, frameRate string) string {
	return fmt.Sprintf(`{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":%d,"height":%d,"r_frame_rate":"%s","pix_fmt":"yuv420p","bit_rate":"1000"}],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`, width, height, frameRate)
}

func probeJSONNoVideoStream() string {
	return `{"streams":[{"index":0,"codec_type":"audio","codec_name":"aac"}],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`
}

const testFrameMD5A = `#format: frame checksums
0,          0,          0,        1,   921600, 1a79a4d60de6718e8e5b326e338ae533
`

const testFrameMD5B = `#format: frame checksums
0,          0,          0,        1,   921600, deadbeefdeadbeefdeadbeefdeadbeef
`

func softwareJob(srcPath, dstPath string) planner.Job {
	return planner.Job{
		SrcAbsPath:     srcPath,
		SrcRelPath:     "clip.mp4",
		DstAbsPath:     dstPath,
		Codec:          planner.CodecH264,
		HWPath:         capability.PathSoftware,
		VideoCodecName: "libx264",
	}
}

// TestProcessJob_ResumeChain_SkipsAcrossMultipleRuns is the regression test
// for the resume-skip oscillation bug: run 1 processes a file to status
// "ok". Run 2, seeing "ok", skips it and writes a new record with status
// "skipped-already-done". Run 3 must ALSO recognize "skipped-already-done"
// as skip-eligible and skip again -- not fall through and re-transcode.
//
// Against the pre-fix report.ShouldSkip (which only whitelisted "ok" and
// "skipped-original-kept"), run 3 falls through, calls prober.Probe again,
// but this test's FakeRunner only has 3 canned responses (matching run 1's
// call sequence) so the queue is exhausted and Probe gets an empty/invalid
// ffprobe response, making run 3 fail with a JSON-parse error instead of
// reporting "skipped-already-done". That's exactly the failure this test is
// designed to catch.
func TestProcessJob_ResumeChain_SkipsAcrossMultipleRuns(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(outputDir, "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	dstPath := filepath.Join(outputDir, "clip.mp4")

	if err := os.WriteFile(srcPath, bytes.Repeat([]byte{0xAB}, 1000), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		t.Fatalf("creating output dir: %v", err)
	}
	// Pre-create the "encoded" output (FakeRunner doesn't actually write
	// files); keep it smaller than the source so decision.Decide keeps the
	// transcode (status "ok"), matching the bug report's scenario.
	if err := os.WriteFile(dstPath, bytes.Repeat([]byte{0xCD}, 10), 0o644); err != nil {
		t.Fatalf("writing dest file: %v", err)
	}

	job := softwareJob(srcPath, dstPath)
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Verify: false}

	probeOK := probeJSON(1920, 1080, "30/1")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK}, // probe src
		{},                // ffmpeg encode succeeds
		{Stdout: probeOK}, // probe dst
	}}

	// Run 1: no prior report -> full transcode.
	rec1 := processJob(context.Background(), fr, cfg, job, nil, logDir)
	if rec1.Status != "ok" {
		t.Fatalf("run1 Status = %q, want %q (rec=%+v)", rec1.Status, "ok", rec1)
	}
	if len(fr.Calls) != 3 {
		t.Fatalf("run1 exec calls = %d, want 3", len(fr.Calls))
	}

	// Run 2: prior report shows "ok" -> ShouldSkip recognizes it, no exec calls.
	prevReport1 := &report.Report{Files: []report.FileRecord{rec1}}
	rec2 := processJob(context.Background(), fr, cfg, job, prevReport1, logDir)
	if rec2.Status != "skipped-already-done" {
		t.Fatalf("run2 Status = %q, want %q (rec=%+v)", rec2.Status, "skipped-already-done", rec2)
	}
	if len(fr.Calls) != 3 {
		t.Fatalf("run2 should make no exec calls; total calls = %d, want 3", len(fr.Calls))
	}

	// Run 3: prior report shows "skipped-already-done" -> must STILL be
	// treated as skip-eligible, not re-transcoded.
	prevReport2 := &report.Report{Files: []report.FileRecord{rec2}}
	rec3 := processJob(context.Background(), fr, cfg, job, prevReport2, logDir)
	if rec3.Status != "skipped-already-done" {
		t.Fatalf("run3 Status = %q, want %q (rec=%+v) -- resume-skip regression: file was re-transcoded instead of recognized as already done", rec3.Status, "skipped-already-done", rec3)
	}
	if len(fr.Calls) != 3 {
		t.Fatalf("run3 should make no exec calls (file already known-good); total calls = %d, want 3 -- extra calls mean the file was re-transcoded", len(fr.Calls))
	}
}

// TestProcessJob_MissingVideoStream_Fails covers a source file whose probe
// reports no video stream at all: the job must fail cleanly (not panic).
func TestProcessJob_MissingVideoStream_Fails(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(outputDir, "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, []byte("not a real video"), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}

	job := softwareJob(srcPath, filepath.Join(outputDir, "clip.mp4"))
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe"}

	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeJSONNoVideoStream()}, // probe src: audio-only
	}}

	rec := processJob(context.Background(), fr, cfg, job, nil, logDir)

	if rec.Status != "failed" {
		t.Fatalf("Status = %q, want %q (rec=%+v)", rec.Status, "failed", rec)
	}
	if rec.Error == "" {
		t.Error("expected a non-empty Error message")
	}
	if len(fr.Calls) != 1 {
		t.Fatalf("expected exactly 1 exec call (probe src only, no ffmpeg encode attempt); got %d", len(fr.Calls))
	}
}

// TestProcessJob_ResolutionMismatch_Fails covers an output probe whose
// resolution/frame-rate disagrees with the source probe.
func TestProcessJob_ResolutionMismatch_Fails(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(outputDir, "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, []byte("source bytes"), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}

	job := softwareJob(srcPath, filepath.Join(outputDir, "clip.mp4"))
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe"}

	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeJSON(1920, 1080, "30/1")}, // probe src
		{},                                      // ffmpeg encode succeeds
		{Stdout: probeJSON(1280, 720, "30/1")},  // probe dst: mismatched resolution
	}}

	rec := processJob(context.Background(), fr, cfg, job, nil, logDir)

	if rec.Status != "failed" {
		t.Fatalf("Status = %q, want %q (rec=%+v)", rec.Status, "failed", rec)
	}
	wantErr := "resolution or frame rate changed between source and output"
	if rec.Error != wantErr {
		t.Errorf("Error = %q, want %q", rec.Error, wantErr)
	}
}

// TestProcessJob_VerificationFailure_Fails covers verifier.Verify reporting
// a checksum mismatch: the job must fail, and decision.Decide/Apply must
// never run (no DstSize gets set on the failure record).
func TestProcessJob_VerificationFailure_Fails(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(outputDir, "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, []byte("source bytes"), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}

	job := softwareJob(srcPath, filepath.Join(outputDir, "clip.mp4"))
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Verify: true}

	probeOK := probeJSON(1920, 1080, "30/1")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK},       // probe src
		{},                      // ffmpeg encode succeeds
		{Stdout: probeOK},       // probe dst
		{Stdout: testFrameMD5A}, // framemd5 src
		{Stdout: testFrameMD5B}, // framemd5 dst (different checksum -> mismatch)
	}}

	rec := processJob(context.Background(), fr, cfg, job, nil, logDir)

	if rec.Status != "failed" {
		t.Fatalf("Status = %q, want %q (rec=%+v)", rec.Status, "failed", rec)
	}
	if rec.Error != "lossless verification mismatch" {
		t.Errorf("Error = %q, want %q", rec.Error, "lossless verification mismatch")
	}
	// decision.Decide/Apply run after verification and set DstSize on
	// success; a zero DstSize on this failure record confirms that code
	// path was never reached.
	if rec.DstSize != 0 {
		t.Errorf("DstSize = %d, want 0 (decision/apply must not run after verify failure)", rec.DstSize)
	}
	if len(fr.Calls) != 5 {
		t.Fatalf("exec calls = %d, want 5 (probe src, ffmpeg, probe dst, framemd5 src, framemd5 dst)", len(fr.Calls))
	}
}
