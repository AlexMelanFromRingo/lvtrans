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
