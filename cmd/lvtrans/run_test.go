package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"lvtrans/internal/report"
	"lvtrans/internal/xexec"
)

// reportWatcher wraps a runner and records how many records the report file
// held at the moment of each command invocation, so a test can observe the
// report growing DURING the batch rather than only at the end.
type reportWatcher struct {
	inner      xexec.Runner
	reportPath string
	seen       []int
}

func (w *reportWatcher) Run(ctx context.Context, name string, args []string, stdout, stderr io.Writer) error {
	n := 0
	if rep, err := report.Load(w.reportPath); err == nil && rep != nil {
		n = len(rep.Files)
	}
	w.seen = append(w.seen, n)
	return w.inner.Run(ctx, name, args, stdout, stderr)
}

// TestRun_SavesReportIncrementally covers the interrupted-run data loss: the
// report used to be written once, after every job finished, so a Ctrl-C threw
// away the whole batch's progress. Each completed job must now be on disk
// before the next one finishes, and the final report must still be complete
// and correct.
func TestRun_SavesReportIncrementally(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := t.TempDir()
	reportPath := filepath.Join(outputDir, "_report.json")

	for _, name := range []string{"a.mp4", "b.mp4"} {
		if err := os.WriteFile(filepath.Join(inputDir, name), bytes.Repeat([]byte{0xAB}, 1000), 0o644); err != nil {
			t.Fatalf("writing source %s: %v", name, err)
		}
		// FakeRunner never writes files, so stand in for ffmpeg's output.
		// Smaller than the source, so the transcode is kept ("ok").
		if err := os.WriteFile(filepath.Join(outputDir, name), bytes.Repeat([]byte{0xCD}, 10), 0o644); err != nil {
			t.Fatalf("writing output %s: %v", name, err)
		}
	}

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      false,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	probeOK := probeJSON(1920, 1080, "30/1")
	fake := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("no nvenc")}, // capability.Detect -> software path
		{Stdout: probeOK},          // job a: probe src
		{},                         // job a: ffmpeg
		{Stdout: probeOK},          // job a: probe dst
		{Stdout: probeOK},          // job b: probe src
		{},                         // job b: ffmpeg
		{Stdout: probeOK},          // job b: probe dst
	}}
	watcher := &reportWatcher{inner: fake, reportPath: reportPath}

	if err := run(context.Background(), watcher, cfg); err != nil {
		t.Fatalf("run() error: %v", err)
	}

	if len(watcher.seen) != 7 {
		t.Fatalf("exec calls = %d, want 7 (capability probe + 3 per job); seen=%v", len(watcher.seen), watcher.seen)
	}
	// The last call belongs to the second job; by then the first job's record
	// must already be persisted.
	if got := watcher.seen[len(watcher.seen)-1]; got != 1 {
		t.Errorf("report held %d records while the last job was still running, want 1 (job 1's record saved incrementally); seen=%v", got, watcher.seen)
	}

	final, err := report.Load(reportPath)
	if err != nil {
		t.Fatalf("loading final report: %v", err)
	}
	if final == nil || len(final.Files) != 2 {
		t.Fatalf("final report = %+v, want 2 records", final)
	}
	for i, want := range []string{"a.mp4", "b.mp4"} {
		if final.Files[i].RelPath != want {
			t.Errorf("final report record %d RelPath = %q, want %q (final save must keep job order)", i, final.Files[i].RelPath, want)
		}
		if final.Files[i].Status != "ok" {
			t.Errorf("final report record %d Status = %q, want ok", i, final.Files[i].Status)
		}
		if final.Files[i].DstRelPath != want {
			t.Errorf("final report record %d DstRelPath = %q, want %q", i, final.Files[i].DstRelPath, want)
		}
	}
}

// TestRun_CreatesOutputDirBeforeProcessing covers the ordering the
// incremental save depends on: the output directory (and therefore the
// report file's parent) must exist before any job runs.
func TestRun_CreatesOutputDirBeforeProcessing(t *testing.T) {
	inputDir := t.TempDir()
	outputDir := filepath.Join(t.TempDir(), "nested", "out")

	if err := os.WriteFile(filepath.Join(inputDir, "a.mp4"), []byte("src"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      false,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	fake := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: errFake("no nvenc")},         // capability.Detect
		{Stdout: probeJSONNoVideoStream()}, // job a: probe src -> fails the job
	}}

	// The job itself fails (no video stream), but the report must still land.
	if err := run(context.Background(), fake, cfg); err == nil {
		t.Fatal("expected run() to report the failed file")
	}

	if _, err := os.Stat(filepath.Join(outputDir, "_report.json")); err != nil {
		t.Fatalf("report should exist under the freshly created output dir: %v", err)
	}
}
