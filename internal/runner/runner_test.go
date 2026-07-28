package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

func TestRun_WritesLogFileWithAttemptStderr(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	logDir := filepath.Join(dir, "logs")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil, Stderr: "some ffmpeg output"}}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), logDir)

	data, err := os.ReadFile(res.LogPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "some ffmpeg output") {
		t.Errorf("log content = %q, want it to contain the attempt's stderr", log)
	}
	if !strings.Contains(log, "=== attempt 1 ") {
		t.Errorf("log content = %q, want an attempt header", log)
	}
}

// TestRun_LogContainsStderrFromAllAttempts guards the fallback-diagnosability
// regression: when attempt 1 fails on hwaccel and attempt 2 on the muxer,
// their stderr must survive in the log even though attempt 3 succeeded with
// empty stderr. Otherwise the log says nothing about why either fallback
// happened.
func TestRun_LogContainsStderrFromAllAttempts(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	logDir := filepath.Join(dir, "logs")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("hwaccel"), Stderr: "Error: hwaccel initialisation returned error"},
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"},
		{Err: nil, Stderr: "final attempt fine"},
	}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), logDir)

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	data, err := os.ReadFile(res.LogPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"=== attempt 1 (hwDecode=true",
		"Error: hwaccel initialisation returned error",
		"=== attempt 2 (hwDecode=false",
		"Could not find tag for codec opus in stream",
		"=== attempt 3 (hwDecode=false",
		"final attempt fine",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log missing %q; full log:\n%s", want, log)
		}
	}
	if !strings.Contains(log, ".mkv") {
		t.Errorf("log should name the retried .mkv destination; full log:\n%s", log)
	}
}

// TestRun_LogIsWrittenWhenAllAttemptsFail confirms the accumulated log also
// reaches disk on the all-failed path.
func TestRun_LogIsWrittenWhenAllAttemptsFail(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	logDir := filepath.Join(dir, "logs")
	muxerResp := xexec.FakeResponse{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"}
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{muxerResp, muxerResp, muxerResp}}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), logDir)

	if res.Success {
		t.Fatal("expected failure, got success")
	}
	data, err := os.ReadFile(res.LogPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	if got := strings.Count(string(data), "=== attempt "); got != 3 {
		t.Errorf("log has %d attempt headers, want 3; full log:\n%s", got, string(data))
	}
}

// TestRun_MuxerRetryRemovesStaleDestination guards the orphaned-output
// regression: the failed .mp4 attempt may have left a partial file behind,
// and the retry writes to .mkv instead, so nothing must linger at the old
// path.
func TestRun_MuxerRetryRemovesStaleDestination(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.mp4")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}

	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("muxer"), Stderr: "Could not find tag for codec opus in stream"},
		{Err: nil},
	}}
	// Stand in for the partial file ffmpeg leaves behind on a muxer failure:
	// create it before the run so the first (failing) attempt "produced" it.
	if err := os.WriteFile(dst, []byte("partial output"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The successful retry writes the real output; FakeRunner doesn't touch
	// the filesystem, so stand that in too.
	mkvDst := filepath.Join(dir, "out", "a.mkv")
	if err := os.WriteFile(mkvDst, []byte("transcoded output"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := Run(context.Background(), fr, "ffmpeg", testJob(dst), filepath.Join(dir, "logs"))

	if !res.Success {
		t.Fatalf("Success = false, ErrMessage = %q", res.ErrMessage)
	}
	if res.FinalDstPath != mkvDst {
		t.Fatalf("FinalDstPath = %q, want %q", res.FinalDstPath, mkvDst)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("stale destination %q still exists after muxer retry (err=%v)", dst, err)
	}
	if _, err := os.Stat(mkvDst); err != nil {
		t.Errorf("retried destination %q should exist: %v", mkvDst, err)
	}
}
