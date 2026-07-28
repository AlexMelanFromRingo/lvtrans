package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScan_FindsVideosRecursivelyAndIgnoresOthers(t *testing.T) {
	root := t.TempDir()

	mustWrite := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("a.mp4")
	mustWrite("readme.txt")
	mustWrite(filepath.Join("sub", "b.MKV"))
	mustWrite(filepath.Join("sub", "deep", "c.mov"))

	files, err := Scan(root, DefaultExtensions)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("len(files) = %d, want 3: %+v", len(files), files)
	}

	want := map[string]bool{
		"a.mp4":                               true,
		filepath.Join("sub", "b.MKV"):         true,
		filepath.Join("sub", "deep", "c.mov"): true,
	}
	for _, f := range files {
		if !want[f.RelPath] {
			t.Errorf("unexpected file in results: %q", f.RelPath)
		}
		if f.AbsPath != filepath.Join(root, f.RelPath) {
			t.Errorf("AbsPath = %q, want %q", f.AbsPath, filepath.Join(root, f.RelPath))
		}
	}
}

// TestScan_AbsPathIsAbsoluteForRelativeRoot pins the AbsPath contract: these
// paths become ffmpeg arguments, so they must not stay relative just because
// the caller passed a relative root (e.g. -input .).
func TestScan_AbsPathIsAbsoluteForRelativeRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(origWD); err != nil {
			t.Fatal(err)
		}
	})

	files, err := Scan(".", DefaultExtensions)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("len(files) = %d, want 1: %+v", len(files), files)
	}
	if !filepath.IsAbs(files[0].AbsPath) {
		t.Errorf("AbsPath = %q, want an absolute path", files[0].AbsPath)
	}
	if files[0].RelPath != "a.mp4" {
		t.Errorf("RelPath = %q, want %q", files[0].RelPath, "a.mp4")
	}
}

func TestScan_EmptyDirReturnsEmptySlice(t *testing.T) {
	root := t.TempDir()
	files, err := Scan(root, DefaultExtensions)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("len(files) = %d, want 0", len(files))
	}
}
