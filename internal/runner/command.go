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
