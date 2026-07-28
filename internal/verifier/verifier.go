package verifier

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"lvtrans/internal/xexec"
)

// ExtractChecksumLines returns only the frame-checksum lines from ffmpeg's
// framemd5 output, dropping '#'-prefixed header/comment lines (which can
// benignly differ, e.g. container SAR metadata, without pixel data differing).
func ExtractChecksumLines(framemd5Output []byte) []string {
	var lines []string
	for _, line := range strings.Split(string(framemd5Output), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lines = append(lines, trimmed)
	}
	return lines
}

func ChecksumsMatch(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func RunFrameMD5(ctx context.Context, r xexec.Runner, ffmpegPath string, useHWDecode bool, path string) ([]string, error) {
	var args []string
	if useHWDecode {
		args = append(args, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda")
	}
	args = append(args, "-i", path, "-f", "framemd5", "-")

	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffmpegPath, args, &out, &errBuf); err != nil {
		return nil, err
	}
	return ExtractChecksumLines(out.Bytes()), nil
}

// Verify compares src and dst by decoding both to framemd5 and checking
// their frame checksums match exactly.
func Verify(ctx context.Context, r xexec.Runner, ffmpegPath string, useHWDecode bool, srcPath, dstPath string) (bool, error) {
	srcSums, err := RunFrameMD5(ctx, r, ffmpegPath, useHWDecode, srcPath)
	if err != nil {
		return false, err
	}
	dstSums, err := RunFrameMD5(ctx, r, ffmpegPath, useHWDecode, dstPath)
	if err != nil {
		return false, err
	}
	// Fail closed: if no frame checksums were produced for either file,
	// refuse to verify as lossless. This guards against corrupt input,
	// degenerate ffmpeg output, or arg-construction bugs.
	if len(srcSums) == 0 {
		return false, fmt.Errorf("no frame checksums produced for %s, refusing to verify", srcPath)
	}
	return ChecksumsMatch(srcSums, dstSums), nil
}
