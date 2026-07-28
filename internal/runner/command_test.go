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
