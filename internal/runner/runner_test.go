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

func TestRun_MuxerErrorSurfacesAfterSuccessfulHWAccelFallback(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("hwaccel"), Stderr: "Error: hwaccel initialisation returned error"},
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"},
		{Err: nil},
	}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	if res.UsedHWDecode {
		t.Error("UsedHWDecode = true, want false (fell back to software decode on attempt 1)")
	}
	if filepath.Ext(res.FinalDstPath) != ".mkv" {
		t.Errorf("FinalDstPath = %q, want .mkv extension", res.FinalDstPath)
	}
	if len(fr.Calls) != 3 {
		t.Fatalf("len(Calls) = %d, want 3", len(fr.Calls))
	}
	if !hasFlag(fr.Calls[0].Args, "-hwaccel") {
		t.Error("attempt 1 should include -hwaccel")
	}
	if hasFlag(fr.Calls[1].Args, "-hwaccel") {
		t.Error("attempt 2 (software decode after hwaccel fallback) should not include -hwaccel")
	}
	if hasFlag(fr.Calls[2].Args, "-hwaccel") {
		t.Error("attempt 3 (final, .mkv retry) should not include -hwaccel")
	}
}

func TestRun_PersistentMuxerErrorHitsThreeAttemptCap(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	muxerResp := xexec.FakeResponse{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"}
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{muxerResp, muxerResp, muxerResp}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if res.Success {
		t.Fatal("expected failure, got success")
	}
	if len(fr.Calls) != 3 {
		t.Fatalf("len(Calls) = %d, want exactly 3 (loop must stop at the attempt cap, not retry indefinitely)", len(fr.Calls))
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
