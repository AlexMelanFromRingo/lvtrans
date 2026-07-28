package runner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lvtrans/internal/capability"
	"lvtrans/internal/planner"
	"lvtrans/internal/xexec"
)

type Result struct {
	Job          planner.Job
	FinalDstPath string
	UsedHWDecode bool
	Success      bool
	ErrMessage   string
	LogPath      string
	Duration     time.Duration
}

func isHWAccelError(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "hwaccel") || strings.Contains(s, "cuvid") || strings.Contains(s, "cannot load nvcuda")
}

func isMuxerError(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "could not find tag for codec") || strings.Contains(s, "muxer does not support")
}

func withExt(path, ext string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + ext
}

// Run executes job, retrying with software decode on hwaccel failure and
// with a .mkv container on muxer-incompatibility failure. logDir receives
// one log file per job containing the ffmpeg stderr of the final attempt.
func Run(ctx context.Context, r xexec.Runner, ffmpegPath string, job planner.Job, logDir string) Result {
	start := time.Now()
	useHW := job.HWPath == capability.PathNVENC
	dst := job.DstAbsPath

	var lastErrBuf bytes.Buffer
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Result{Job: job, Success: false, ErrMessage: err.Error(), Duration: time.Since(start)}
		}

		args := BuildArgs(job, useHW, dst)
		var out bytes.Buffer
		lastErrBuf.Reset()
		err := r.Run(ctx, ffmpegPath, args, &out, &lastErrBuf)
		if err == nil {
			logPath := writeLog(logDir, job.SrcRelPath, lastErrBuf.String())
			return Result{
				Job:          job,
				FinalDstPath: dst,
				UsedHWDecode: useHW,
				Success:      true,
				LogPath:      logPath,
				Duration:     time.Since(start),
			}
		}
		lastErr = err

		stderr := lastErrBuf.String()
		if useHW && isHWAccelError(stderr) {
			useHW = false
			continue
		}
		if isMuxerError(stderr) {
			dst = withExt(dst, ".mkv")
			continue
		}
		break
	}

	logPath := writeLog(logDir, job.SrcRelPath, lastErrBuf.String())
	return Result{
		Job:        job,
		Success:    false,
		ErrMessage: lastErr.Error(),
		LogPath:    logPath,
		Duration:   time.Since(start),
	}
}

func writeLog(logDir, relPath, content string) string {
	logPath := filepath.Join(logDir, relPath+".log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	_ = os.WriteFile(logPath, []byte(content), 0o644)
	return logPath
}
