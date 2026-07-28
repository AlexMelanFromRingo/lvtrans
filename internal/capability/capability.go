package capability

import (
	"bytes"
	"context"

	"lvtrans/internal/xexec"
)

type HardwarePath int

const (
	PathSoftware HardwarePath = iota
	PathNVENC
)

// Detect probes whether hevc_nvenc lossless encoding is usable on this
// machine by attempting a trivial one-frame encode. A newer/older driver or
// a non-NVIDIA machine simply fails this probe, causing a software fallback.
func Detect(ctx context.Context, r xexec.Runner, ffmpegPath string) HardwarePath {
	args := []string{
		"-hide_banner",
		"-f", "lavfi", "-i", "nullsrc=s=256x256:d=0.1",
		"-c:v", "hevc_nvenc", "-preset", "lossless", "-rc", "constqp", "-qp", "0",
		"-f", "null", "-",
	}
	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffmpegPath, args, &out, &errBuf); err != nil {
		return PathSoftware
	}
	return PathNVENC
}
