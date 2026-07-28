package decision

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDecide(t *testing.T) {
	cases := []struct {
		name             string
		alwaysTranscode  bool
		srcSize, dstSize int64
		want             Action
	}{
		{"smaller output kept", false, 100, 50, ActionKeepTranscoded},
		{"larger output falls back to original", false, 100, 150, ActionKeepOriginal},
		{"always-transcode keeps larger output", true, 100, 150, ActionKeepTranscoded},
		{"equal size kept as transcoded", false, 100, 100, ActionKeepTranscoded},
	}
	for _, c := range cases {
		got := Decide(c.alwaysTranscode, c.srcSize, c.dstSize)
		if got != c.want {
			t.Errorf("%s: Decide() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestApply_KeepOriginal_CopiesSourceBytesOverDst(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	dst := filepath.Join(dir, "dst.mp4")

	if err := os.WriteFile(src, []byte("original-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("transcoded-bigger-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Apply(ActionKeepOriginal, src, dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original-bytes" {
		t.Errorf("dst content = %q, want original-bytes", string(got))
	}
}

func TestApply_KeepTranscoded_LeavesDstUntouched(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	dst := filepath.Join(dir, "dst.mp4")
	if err := os.WriteFile(src, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("transcoded"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Apply(ActionKeepTranscoded, src, dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, _ := os.ReadFile(dst)
	if string(got) != "transcoded" {
		t.Errorf("dst content = %q, want unchanged transcoded", string(got))
	}
}
