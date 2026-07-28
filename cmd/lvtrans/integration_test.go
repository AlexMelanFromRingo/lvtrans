package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func ffmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

func generateTestClip(t *testing.T, path string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "testsrc2=duration=1:size=320x240:rate=10", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("generating test clip: %v: %s", err, stderr.String())
	}
}

func TestRun_EndToEnd(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not available on PATH, skipping end-to-end test")
	}

	inputDir := t.TempDir()
	outputDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(inputDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	generateTestClip(t, filepath.Join(inputDir, "sub", "clip.mp4"))

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      true,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("Run() error: %v", err)
	}

	outPath := filepath.Join(outputDir, "sub", "clip.mp4")
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected output file at %s: %v", outPath, err)
	}

	reportPath := filepath.Join(outputDir, "_report.json")
	if _, err := os.Stat(reportPath); err != nil {
		t.Fatalf("expected report at %s: %v", reportPath, err)
	}
}

func TestRun_EndToEnd_ResumeSkipsUnchangedFile(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not available on PATH, skipping end-to-end test")
	}

	inputDir := t.TempDir()
	outputDir := t.TempDir()
	generateTestClip(t, filepath.Join(inputDir, "clip.mp4"))

	cfg := Config{
		InputDir:    inputDir,
		OutputDir:   outputDir,
		Codec:       "h264",
		Jobs:        1,
		Verify:      true,
		FFmpegPath:  "ffmpeg",
		FFprobePath: "ffprobe",
	}

	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("first Run() error: %v", err)
	}
	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("second Run() error: %v", err)
	}
}
