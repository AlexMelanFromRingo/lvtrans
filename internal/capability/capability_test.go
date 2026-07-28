package capability

import (
	"context"
	"errors"
	"testing"

	"lvtrans/internal/xexec"
)

func TestDetect_ReturnsNVENCWhenProbeEncodeSucceeds(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil}}}
	got := Detect(context.Background(), fr, "ffmpeg")
	if got != PathNVENC {
		t.Errorf("Detect() = %v, want PathNVENC", got)
	}
}

func TestDetect_ReturnsSoftwareWhenProbeEncodeFails(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: errors.New("no nvenc device")}}}
	got := Detect(context.Background(), fr, "ffmpeg")
	if got != PathSoftware {
		t.Errorf("Detect() = %v, want PathSoftware", got)
	}
}

func TestDetect_InvokesFFmpegWithHEVCNVENCLosslessProbe(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{{Err: nil}}}
	Detect(context.Background(), fr, "ffmpeg")
	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1", len(fr.Calls))
	}
	args := fr.Calls[0].Args
	found := false
	for i, a := range args {
		if a == "hevc_nvenc" && i > 0 && args[i-1] == "-c:v" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected -c:v hevc_nvenc in args, got %v", args)
	}
}
