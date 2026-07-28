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
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Codec: "h264", OutputDir: outputDir, Verify: false}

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

	// Run 4: same unchanged file, but the run now targets a DIFFERENT codec.
	// The prior record describes an h264 output, so it must NOT be skipped --
	// otherwise the old output is silently kept while the new report claims
	// the new codec.
	hevcJob := job
	hevcJob.Codec = planner.CodecHEVC
	hevcJob.VideoCodecName = "libx265"
	hevcCfg := cfg
	hevcCfg.Codec = "hevc"

	fr2 := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK}, // probe src
		{},                // ffmpeg encode succeeds
		{Stdout: probeOK}, // probe dst
	}}
	rec4 := processJob(context.Background(), fr2, hevcCfg, hevcJob, prevReport2, logDir)
	if rec4.Status != "ok" {
		t.Fatalf("run4 (codec change) Status = %q, want %q (rec=%+v)", rec4.Status, "ok", rec4)
	}
	if len(fr2.Calls) != 3 {
		t.Fatalf("run4 exec calls = %d, want 3 -- a codec change must force a real re-transcode, not a silent skip", len(fr2.Calls))
	}
	if rec4.Codec != "hevc" {
		t.Errorf("run4 Codec = %q, want %q", rec4.Codec, "hevc")
	}
}

// TestProcessJob_VerifyEnabledForcesReprocessingOfUnverifiedRecord covers the
// other half of the config-sensitivity fix: a record produced by a
// -no-verify run carries Verified=false, so a later verifying run must
// reprocess it instead of skipping and inheriting an unverified output.
func TestProcessJob_VerifyEnabledForcesReprocessingOfUnverifiedRecord(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(outputDir, "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	dstPath := filepath.Join(outputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, bytes.Repeat([]byte{0xAB}, 1000), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}
	if err := os.WriteFile(dstPath, bytes.Repeat([]byte{0xCD}, 10), 0o644); err != nil {
		t.Fatalf("writing dest file: %v", err)
	}

	job := softwareJob(srcPath, dstPath)
	probeOK := probeJSON(1920, 1080, "30/1")

	// Run 1: verification disabled -> record is unverified.
	noVerifyCfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Codec: "h264", OutputDir: outputDir, Verify: false}
	fr1 := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK}, {}, {Stdout: probeOK},
	}}
	rec1 := processJob(context.Background(), fr1, noVerifyCfg, job, nil, logDir)
	if rec1.Status != "ok" {
		t.Fatalf("run1 Status = %q, want ok (rec=%+v)", rec1.Status, rec1)
	}
	if rec1.Verified {
		t.Fatal("run1 record should not be marked Verified when cfg.Verify is false")
	}

	// Run 2: verification enabled -> must reprocess and verify.
	verifyCfg := noVerifyCfg
	verifyCfg.Verify = true
	fr2 := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK},       // probe src
		{},                      // ffmpeg encode
		{Stdout: probeOK},       // probe dst
		{Stdout: testFrameMD5A}, // framemd5 src
		{Stdout: testFrameMD5A}, // framemd5 dst (match)
	}}
	rec2 := processJob(context.Background(), fr2, verifyCfg, job, &report.Report{Files: []report.FileRecord{rec1}}, logDir)
	if rec2.Status != "ok" {
		t.Fatalf("run2 Status = %q, want ok (rec=%+v)", rec2.Status, rec2)
	}
	if len(fr2.Calls) != 5 {
		t.Fatalf("run2 exec calls = %d, want 5 -- an unverified prior record must not be skipped by a verifying run", len(fr2.Calls))
	}
	if !rec2.Verified {
		t.Error("run2 record should be marked Verified after a successful verification")
	}
}

// TestProcessJob_KeepOriginalAfterMuxerRetry_WritesToSourceExtension is the
// regression test for the wrong-file / orphaned-file bug: when a muxer retry
// moves the output to .mkv and the transcode then turns out larger than the
// source, the kept original must land at the job's own mirrored .mp4 path
// with the source's exact bytes -- not be copied into the .mkv path -- and
// the discarded .mkv must not linger in the output tree.
func TestProcessJob_KeepOriginalAfterMuxerRetry_WritesToSourceExtension(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(t.TempDir(), "_logs") // outside outputDir, so the output listing stays clean

	srcBytes := bytes.Repeat([]byte{0xAB}, 100)
	srcPath := filepath.Join(inputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, srcBytes, 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}

	dstPath := filepath.Join(outputDir, "clip.mp4")
	mkvPath := filepath.Join(outputDir, "clip.mkv")
	// Partial file left behind by the failed .mp4 attempt.
	if err := os.WriteFile(dstPath, []byte("partial"), 0o644); err != nil {
		t.Fatalf("writing partial output: %v", err)
	}
	// The successful .mkv retry's output, deliberately larger than the source
	// so decision.Decide picks ActionKeepOriginal.
	if err := os.WriteFile(mkvPath, bytes.Repeat([]byte{0xCD}, 500), 0o644); err != nil {
		t.Fatalf("writing mkv output: %v", err)
	}

	job := softwareJob(srcPath, dstPath)
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Codec: "h264", OutputDir: outputDir, Verify: false}

	probeOK := probeJSON(1920, 1080, "30/1")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK}, // probe src
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"}, // ffmpeg attempt 1 (.mp4)
		{},                // ffmpeg attempt 2 (.mkv) succeeds
		{Stdout: probeOK}, // probe dst
	}}

	rec := processJob(context.Background(), fr, cfg, job, nil, logDir)

	if rec.Status != "skipped-original-kept" {
		t.Fatalf("Status = %q, want %q (rec=%+v)", rec.Status, "skipped-original-kept", rec)
	}

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("kept original should live at %s: %v", dstPath, err)
	}
	if !bytes.Equal(got, srcBytes) {
		t.Errorf("kept file at %s has %d bytes, want the source's exact %d bytes", dstPath, len(got), len(srcBytes))
	}
	if _, err := os.Stat(mkvPath); !os.IsNotExist(err) {
		t.Errorf("discarded transcode %s should have been removed (err=%v)", mkvPath, err)
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "clip.mp4" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("output dir contains %v, want exactly [clip.mp4] (no orphaned files)", names)
	}

	if rec.DstRelPath != "clip.mp4" {
		t.Errorf("DstRelPath = %q, want %q", rec.DstRelPath, "clip.mp4")
	}
	if rec.DstSize != int64(len(srcBytes)) {
		t.Errorf("DstSize = %d, want %d (the kept original's size)", rec.DstSize, len(srcBytes))
	}
}

// TestProcessJob_KeepTranscodedAfterMuxerRetry_RecordsMKVPath confirms the
// other half: when the transcode IS kept, the report points at the retried
// .mkv path that actually holds it.
func TestProcessJob_KeepTranscodedAfterMuxerRetry_RecordsMKVPath(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	logDir := filepath.Join(t.TempDir(), "_logs")

	srcPath := filepath.Join(inputDir, "clip.mp4")
	if err := os.WriteFile(srcPath, bytes.Repeat([]byte{0xAB}, 500), 0o644); err != nil {
		t.Fatalf("writing source file: %v", err)
	}
	dstPath := filepath.Join(outputDir, "clip.mp4")
	mkvPath := filepath.Join(outputDir, "clip.mkv")
	if err := os.WriteFile(mkvPath, bytes.Repeat([]byte{0xCD}, 100), 0o644); err != nil {
		t.Fatalf("writing mkv output: %v", err)
	}

	job := softwareJob(srcPath, dstPath)
	cfg := Config{FFmpegPath: "ffmpeg", FFprobePath: "ffprobe", Codec: "h264", OutputDir: outputDir, Verify: false}

	probeOK := probeJSON(1920, 1080, "30/1")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: probeOK},
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"},
		{},
		{Stdout: probeOK},
	}}

	rec := processJob(context.Background(), fr, cfg, job, nil, logDir)

	if rec.Status != "ok" {
		t.Fatalf("Status = %q, want %q (rec=%+v)", rec.Status, "ok", rec)
	}
	if rec.DstRelPath != "clip.mkv" {
		t.Errorf("DstRelPath = %q, want %q", rec.DstRelPath, "clip.mkv")
	}
	if _, err := os.Stat(mkvPath); err != nil {
		t.Errorf("transcoded output should remain at %s: %v", mkvPath, err)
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

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
func errFake(msg string) error  { return fakeErr(msg) }
