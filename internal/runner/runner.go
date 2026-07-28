package runner

import (
	"bytes"
	"context"
	"fmt"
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

// removeStaleAttempt deletes a failed attempt's output file. A missing file
// is the normal case (ffmpeg may have bailed before creating it) and any
// other failure is ignored on purpose: cleanup must never turn a successful
// retry into an error.
func removeStaleAttempt(path string) {
	_ = os.Remove(path)
}

// Run executes job, retrying with software decode on hwaccel failure and
// with a .mkv container on muxer-incompatibility failure. logDir receives
// one log file per job containing the ffmpeg stderr of every attempt, each
// preceded by a header naming the attempt's decode path and destination, so
// the reason a fallback was taken stays diagnosable after a later attempt
// succeeds.
func Run(ctx context.Context, r xexec.Runner, ffmpegPath string, job planner.Job, logDir string) Result {
	start := time.Now()
	useHW := job.HWPath == capability.PathNVENC
	dst := job.DstAbsPath

	var log bytes.Buffer
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Result{Job: job, Success: false, ErrMessage: err.Error(), Duration: time.Since(start)}
		}

		fmt.Fprintf(&log, "=== attempt %d (hwDecode=%v, dst=%q) ===\n", attempt+1, useHW, dst)

		args := BuildArgs(job, useHW, dst)
		var out, errBuf bytes.Buffer
		err := r.Run(ctx, ffmpegPath, args, &out, &errBuf)
		appendAttemptLog(&log, errBuf.String())

		if err == nil {
			logPath := writeLog(logDir, job.SrcRelPath, log.String())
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

		stderr := errBuf.String()
		if useHW && isHWAccelError(stderr) {
			// Same destination path, so ffmpeg's own -y overwrites whatever
			// the failed attempt left behind.
			useHW = false
			continue
		}
		if isMuxerError(stderr) {
			// The retry writes to a different path, so anything the failed
			// attempt left at the old one would be orphaned in the output
			// tree (and could later be mistaken for a real result).
			removeStaleAttempt(dst)
			dst = withExt(dst, ".mkv")
			continue
		}
		break
	}

	logPath := writeLog(logDir, job.SrcRelPath, log.String())
	return Result{
		Job:        job,
		Success:    false,
		ErrMessage: lastErr.Error(),
		LogPath:    logPath,
		Duration:   time.Since(start),
	}
}

func appendAttemptLog(log *bytes.Buffer, stderr string) {
	log.WriteString(stderr)
	if stderr != "" && !strings.HasSuffix(stderr, "\n") {
		log.WriteString("\n")
	}
}

func writeLog(logDir, relPath, content string) string {
	logPath := filepath.Join(logDir, relPath+".log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	_ = os.WriteFile(logPath, []byte(content), 0o644)
	return logPath
}
