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

// TestShouldSkip_SkippedAlreadyDoneIsSkipEligible guards against the
// resume-skip oscillation regression: a record written with status
// "skipped-already-done" (the status processJob's skip branch itself
// writes) must be recognized as skip-eligible on the next run, or a file
// that is skipped on one run gets fully re-transcoded on the next.
func TestShouldSkip_SkippedAlreadyDoneIsSkipEligible(t *testing.T) {
	modTime := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	r := &Report{Files: []FileRecord{
		{RelPath: "a.mp4", Status: "skipped-already-done", SrcSize: 100, SrcModTime: modTime},
	}}

	if !r.ShouldSkip("a.mp4", 100, modTime) {
		t.Error("expected skipped-already-done status (unchanged size/mtime) to be skip-eligible")
	}
	if r.ShouldSkip("a.mp4", 999, modTime) {
		t.Error("expected skipped-already-done with changed size to not be skippable")
	}
}
