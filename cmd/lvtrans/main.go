package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lvtrans/internal/capability"
	"lvtrans/internal/decision"
	"lvtrans/internal/planner"
	"lvtrans/internal/prober"
	"lvtrans/internal/report"
	"lvtrans/internal/runner"
	"lvtrans/internal/scanner"
	"lvtrans/internal/scheduler"
	"lvtrans/internal/verifier"
	"lvtrans/internal/xexec"
)

func main() {
	cfg, err := ParseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	if err := Run(context.Background(), cfg); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func Run(ctx context.Context, cfg Config) error {
	r := xexec.SystemRunner{}

	files, err := scanner.Scan(cfg.InputDir, scanner.DefaultExtensions)
	if err != nil {
		return fmt.Errorf("scanning input: %w", err)
	}

	hw := capability.Detect(ctx, r, cfg.FFmpegPath)

	codec := planner.CodecHEVC
	if cfg.Codec == "h264" {
		codec = planner.CodecH264
	}
	jobs := planner.BuildJobs(files, cfg.OutputDir, codec, hw)

	reportPath := filepath.Join(cfg.OutputDir, "_report.json")
	var prevReport *report.Report
	if !cfg.Force {
		prevReport, err = report.Load(reportPath)
		if err != nil {
			return fmt.Errorf("loading previous report: %w", err)
		}
	}

	if cfg.DryRun {
		for _, j := range jobs {
			fmt.Printf("PLAN %s -> %s (codec=%s)\n", j.SrcRelPath, j.DstAbsPath, j.VideoCodecName)
		}
		return nil
	}

	logDir := filepath.Join(cfg.OutputDir, "_logs")
	tasks := make([]scheduler.Task[report.FileRecord], 0, len(jobs))
	for _, job := range jobs {
		job := job
		tasks = append(tasks, func(ctx context.Context) report.FileRecord {
			return processJob(ctx, r, cfg, job, prevReport, logDir)
		})
	}

	records := scheduler.RunAll(ctx, cfg.Jobs, tasks)

	newReport := &report.Report{GeneratedAt: time.Now(), Files: records}
	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return fmt.Errorf("creating output dir: %w", err)
	}
	if err := report.Save(reportPath, newReport); err != nil {
		return fmt.Errorf("saving report: %w", err)
	}

	failed := 0
	for _, rec := range records {
		fmt.Printf("%-22s %s\n", rec.Status, rec.RelPath)
		if rec.Status == "failed" {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d file(s) failed", failed)
	}
	return nil
}

// outputRelPath expresses absPath relative to the output root, for the
// report's dst_rel_path. It falls back to the absolute path if the two
// cannot be related (different volumes on Windows, say).
func outputRelPath(outputDir, absPath string) string {
	absOut, err := filepath.Abs(outputDir)
	if err != nil {
		absOut = outputDir
	}
	rel, err := filepath.Rel(absOut, absPath)
	if err != nil {
		return absPath
	}
	return rel
}

func processJob(ctx context.Context, r xexec.Runner, cfg Config, job planner.Job, prevReport *report.Report, logDir string) report.FileRecord {
	failed := func(msg string) report.FileRecord {
		return report.FileRecord{
			RelPath:         job.SrcRelPath,
			Status:          "failed",
			Codec:           string(job.Codec),
			AlwaysTranscode: cfg.AlwaysTranscode,
			Error:           msg,
		}
	}

	srcStat, err := os.Stat(job.SrcAbsPath)
	if err != nil {
		return failed(err.Error())
	}

	if prevReport.ShouldSkip(job.SrcRelPath, srcStat.Size(), srcStat.ModTime(), cfg.Codec, cfg.AlwaysTranscode, cfg.Verify) {
		// Carry the prior record forward wholesale (dst path, sizes, hw
		// path, verified flag, ...) so a skipped file keeps describing the
		// output that actually exists on disk.
		prev, _ := prevReport.Lookup(job.SrcRelPath)
		prev.RelPath = job.SrcRelPath
		prev.Status = "skipped-already-done"
		prev.SrcSize = srcStat.Size()
		prev.SrcModTime = srcStat.ModTime()
		prev.Codec = string(job.Codec)
		prev.DurationMS = 0
		prev.Error = ""
		return prev
	}

	start := time.Now()

	srcMedia, err := prober.Probe(ctx, r, cfg.FFprobePath, job.SrcAbsPath)
	if err != nil {
		return failed(fmt.Sprintf("probing source: %v", err))
	}
	srcVideo, ok := srcMedia.VideoStream()
	if !ok {
		return failed("no video stream found in source")
	}

	res := runner.Run(ctx, r, cfg.FFmpegPath, job, logDir)
	if !res.Success {
		return report.FileRecord{
			RelPath:         job.SrcRelPath,
			Status:          "failed",
			SrcSize:         srcStat.Size(),
			SrcModTime:      srcStat.ModTime(),
			Codec:           string(job.Codec),
			AlwaysTranscode: cfg.AlwaysTranscode,
			Width:           srcVideo.Width,
			Height:          srcVideo.Height,
			FrameRate:       srcVideo.RFrameRate,
			Error:           res.ErrMessage,
			DurationMS:      time.Since(start).Milliseconds(),
		}
	}

	dstMedia, err := prober.Probe(ctx, r, cfg.FFprobePath, res.FinalDstPath)
	if err != nil {
		return failed(fmt.Sprintf("probing output: %v", err))
	}
	dstVideo, ok := dstMedia.VideoStream()
	if !ok || dstVideo.Width != srcVideo.Width || dstVideo.Height != srcVideo.Height || dstVideo.RFrameRate != srcVideo.RFrameRate {
		return failed("resolution or frame rate changed between source and output")
	}

	verified := false
	if cfg.Verify {
		ok, verr := verifier.Verify(ctx, r, cfg.FFmpegPath, res.UsedHWDecode, job.SrcAbsPath, res.FinalDstPath)
		if verr != nil || !ok {
			msg := "lossless verification mismatch"
			if verr != nil {
				msg = verr.Error()
			}
			return report.FileRecord{
				RelPath:         job.SrcRelPath,
				Status:          "failed",
				SrcSize:         srcStat.Size(),
				SrcModTime:      srcStat.ModTime(),
				Codec:           string(job.Codec),
				AlwaysTranscode: cfg.AlwaysTranscode,
				Error:           msg,
				DurationMS:      time.Since(start).Milliseconds(),
			}
		}
		verified = true
	}

	dstStat, err := os.Stat(res.FinalDstPath)
	if err != nil {
		return failed(err.Error())
	}

	action := decision.Decide(cfg.AlwaysTranscode, srcStat.Size(), dstStat.Size())

	// A kept original belongs at the job's own mirrored destination, i.e.
	// with the source's container extension. res.FinalDstPath may be a .mkv
	// path chosen by a muxer retry; copying the original's bytes there would
	// produce e.g. MP4 bytes in a file named .mkv.
	finalPath := res.FinalDstPath
	if action == decision.ActionKeepOriginal {
		finalPath = job.DstAbsPath
	}
	if err := decision.Apply(action, job.SrcAbsPath, finalPath); err != nil {
		return failed(err.Error())
	}
	if action == decision.ActionKeepOriginal && res.FinalDstPath != finalPath {
		// The transcoded output is discarded; don't leave it behind under
		// the retried extension.
		_ = os.Remove(res.FinalDstPath)
	}

	finalSize := dstStat.Size()
	if action == decision.ActionKeepOriginal {
		finalSize = srcStat.Size()
	}

	return report.FileRecord{
		RelPath:         job.SrcRelPath,
		DstRelPath:      outputRelPath(cfg.OutputDir, finalPath),
		Status:          string(action),
		SrcSize:         srcStat.Size(),
		DstSize:         finalSize,
		SrcModTime:      srcStat.ModTime(),
		UsedHW:          res.UsedHWDecode,
		Codec:           string(job.Codec),
		AlwaysTranscode: cfg.AlwaysTranscode,
		Verified:        verified,
		Width:           srcVideo.Width,
		Height:          srcVideo.Height,
		FrameRate:       srcVideo.RFrameRate,
		DurationMS:      time.Since(start).Milliseconds(),
	}
}
