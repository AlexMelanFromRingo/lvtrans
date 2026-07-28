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
