package verifier

import (
	"context"
	"testing"

	"lvtrans/internal/xexec"
)

const sampleFrameMD5 = `#format: frame checksums
#version: 2
#hash: MD5
#software: Lavf60.16.100
#tb 0: 1/30
0,          0,          0,        1,   921600, 1a79a4d60de6718e8e5b326e338ae533
0,          1,          1,        1,   921600, 2b00042f7481c7b056c4b410d28f33cf
`

func TestExtractChecksumLines_DropsHeaderComments(t *testing.T) {
	lines := ExtractChecksumLines([]byte(sampleFrameMD5))
	if len(lines) != 2 {
		t.Fatalf("len(lines) = %d, want 2: %v", len(lines), lines)
	}
	if lines[0] != "0,          0,          0,        1,   921600, 1a79a4d60de6718e8e5b326e338ae533" {
		t.Errorf("lines[0] = %q", lines[0])
	}
}

func TestChecksumsMatch(t *testing.T) {
	a := []string{"x", "y"}
	b := []string{"x", "y"}
	c := []string{"x", "z"}
	if !ChecksumsMatch(a, b) {
		t.Error("expected a and b to match")
	}
	if ChecksumsMatch(a, c) {
		t.Error("expected a and c to not match")
	}
	if ChecksumsMatch(a, []string{"x"}) {
		t.Error("expected different lengths to not match")
	}
}

func TestVerify_ReturnsTrueWhenChecksumsIdentical(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
		{Stdout: sampleFrameMD5},
	}}
	ok, err := Verify(context.Background(), fr, "ffmpeg", true, "/in/a.mp4", "/out/a.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected Verify to return true for identical checksums")
	}
}

func TestVerify_ReturnsFalseWhenChecksumsDiffer(t *testing.T) {
	other := `#format: frame checksums
0,          0,          0,        1,   921600, deadbeefdeadbeefdeadbeefdeadbeef
`
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
		{Stdout: other},
	}}
	ok, err := Verify(context.Background(), fr, "ffmpeg", true, "/in/a.mp4", "/out/a.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected Verify to return false for differing checksums")
	}
}
