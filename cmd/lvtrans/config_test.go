package main

import "testing"

func TestParseFlags_Valid(t *testing.T) {
	cfg, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-codec", "hevc",
		"-jobs", "3",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.InputDir != "/videos/in" {
		t.Errorf("InputDir = %q, want /videos/in", cfg.InputDir)
	}
	if cfg.OutputDir != "/videos/out" {
		t.Errorf("OutputDir = %q, want /videos/out", cfg.OutputDir)
	}
	if cfg.Codec != "hevc" {
		t.Errorf("Codec = %q, want hevc", cfg.Codec)
	}
	if cfg.Jobs != 3 {
		t.Errorf("Jobs = %d, want 3", cfg.Jobs)
	}
	if cfg.AlwaysTranscode {
		t.Errorf("AlwaysTranscode default should be false")
	}
	if !cfg.Verify {
		t.Errorf("Verify default should be true")
	}
	if cfg.FFmpegPath != "ffmpeg" {
		t.Errorf("FFmpegPath default = %q, want ffmpeg", cfg.FFmpegPath)
	}
	if cfg.FFprobePath != "ffprobe" {
		t.Errorf("FFprobePath default = %q, want ffprobe", cfg.FFprobePath)
	}
}

func TestParseFlags_MissingInput(t *testing.T) {
	_, err := ParseFlags([]string{"-output", "/videos/out"})
	if err == nil {
		t.Fatal("expected error for missing -input, got nil")
	}
}

func TestParseFlags_MissingOutput(t *testing.T) {
	_, err := ParseFlags([]string{"-input", "/videos/in"})
	if err == nil {
		t.Fatal("expected error for missing -output, got nil")
	}
}

func TestParseFlags_InvalidCodec(t *testing.T) {
	_, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-codec", "av1",
	})
	if err == nil {
		t.Fatal("expected error for invalid -codec, got nil")
	}
}

func TestParseFlags_InvalidJobs(t *testing.T) {
	_, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-jobs", "0",
	})
	if err == nil {
		t.Fatal("expected error for -jobs 0, got nil")
	}
}

// TestParseFlags_OutputInsideInput guards the self-consuming-output bug:
// with -output under -input, every rerun rescans its own previous output and
// nests one level deeper forever.
func TestParseFlags_OutputInsideInput(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		output    string
		wantError bool
	}{
		{name: "output equals input", input: "/media/vids", output: "/media/vids", wantError: true},
		{name: "output equals input, trailing slash", input: "/media/vids/", output: "/media/vids", wantError: true},
		{name: "output nested inside input", input: "/media/vids", output: "/media/vids/lossless", wantError: true},
		{name: "output nested deeper inside input", input: "/media/vids", output: "/media/vids/a/b/c", wantError: true},
		{name: "output sibling of input", input: "/media/vids", output: "/media/lossless", wantError: false},
		{name: "output unrelated to input", input: "/media/vids", output: "/tmp/out", wantError: false},
		{name: "output is parent of input", input: "/media/vids/sub", output: "/media/vids", wantError: false},
		{name: "output shares a name prefix with input", input: "/media/vids", output: "/media/vids-out", wantError: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseFlags([]string{"-input", tt.input, "-output", tt.output})
			if tt.wantError && err == nil {
				t.Fatalf("ParseFlags(-input %s -output %s) = nil error, want rejection", tt.input, tt.output)
			}
			if !tt.wantError && err != nil {
				t.Fatalf("ParseFlags(-input %s -output %s) = %v, want acceptance", tt.input, tt.output, err)
			}
		})
	}
}

func TestParseFlags_NoVerifyFlipsVerifyToFalse(t *testing.T) {
	cfg, err := ParseFlags([]string{
		"-input", "/videos/in",
		"-output", "/videos/out",
		"-no-verify",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Verify {
		t.Error("Verify should be false when -no-verify is passed")
	}
}
