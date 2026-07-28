package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
)

type Config struct {
	InputDir        string
	OutputDir       string
	Codec           string
	Jobs            int
	AlwaysTranscode bool
	Force           bool
	Verify          bool
	DryRun          bool
	FFmpegPath      string
	FFprobePath     string
}

// isInside reports whether outer contains inner, or is the same directory.
// Writing output into the input tree makes each run scan its own previous
// output, so the tree regrows one level deeper on every rerun
// (out/a.mp4 -> out/out/a.mp4 -> ...) and resume never matches. The reverse
// nesting (input inside output) is harmless and is not checked.
func isInside(outer, inner string) (bool, error) {
	absOuter, err := filepath.Abs(outer)
	if err != nil {
		return false, fmt.Errorf("resolving -input %q: %w", outer, err)
	}
	absInner, err := filepath.Abs(inner)
	if err != nil {
		return false, fmt.Errorf("resolving -output %q: %w", inner, err)
	}
	rel, err := filepath.Rel(absOuter, absInner)
	if err != nil {
		// Unrelated roots (e.g. different Windows volumes): not nested.
		return false, nil
	}
	if rel == "." {
		return true, nil
	}
	// Anything that has to walk up out of absOuter first is outside it. The
	// separator matters: a child directory can legitimately be named "..foo".
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

func ParseFlags(args []string) (Config, error) {
	fs := flag.NewFlagSet("lvtrans", flag.ContinueOnError)
	input := fs.String("input", "", "input directory to scan recursively (required)")
	output := fs.String("output", "", "output directory (required)")
	codec := fs.String("codec", "hevc", "target codec: h264 or hevc")
	jobs := fs.Int("jobs", 2, "number of concurrent ffmpeg jobs")
	alwaysTranscode := fs.Bool("always-transcode", false, "keep transcoded output even if larger than source")
	force := fs.Bool("force", false, "ignore previous report and re-encode everything")
	noVerify := fs.Bool("no-verify", false, "skip lossless verification after encoding")
	dryRun := fs.Bool("dry-run", false, "print planned jobs without encoding")
	ffmpegPath := fs.String("ffmpeg", "ffmpeg", "path to ffmpeg binary")
	ffprobePath := fs.String("ffprobe", "ffprobe", "path to ffprobe binary")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	if *input == "" {
		return Config{}, errors.New("-input is required")
	}
	if *output == "" {
		return Config{}, errors.New("-output is required")
	}
	if *codec != "h264" && *codec != "hevc" {
		return Config{}, fmt.Errorf("-codec must be h264 or hevc, got %q", *codec)
	}
	if *jobs < 1 {
		return Config{}, fmt.Errorf("-jobs must be >= 1, got %d", *jobs)
	}
	inside, err := isInside(*input, *output)
	if err != nil {
		return Config{}, err
	}
	if inside {
		return Config{}, errors.New("-output must not be inside -input (or the same directory)")
	}

	return Config{
		InputDir:        *input,
		OutputDir:       *output,
		Codec:           *codec,
		Jobs:            *jobs,
		AlwaysTranscode: *alwaysTranscode,
		Force:           *force,
		Verify:          !*noVerify,
		DryRun:          *dryRun,
		FFmpegPath:      *ffmpegPath,
		FFprobePath:     *ffprobePath,
	}, nil
}
