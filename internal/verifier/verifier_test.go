package verifier

import (
	"context"
	"errors"
	"reflect"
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

// Test 1: RunFrameMD5 argument construction with useHWDecode true and false
func TestRunFrameMD5_ArgConstruction_WithHWDecode(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
	}}
	_, err := RunFrameMD5(context.Background(), fr, "ffmpeg", true, "/in/video.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify exactly one call was made
	if len(fr.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(fr.Calls))
	}

	call := fr.Calls[0]
	if call.Name != "ffmpeg" {
		t.Errorf("expected ffmpeg, got %s", call.Name)
	}

	// Check that -hwaccel is present but -hwaccel_output_format is NOT present when useHWDecode=true
	// (framemd5 output needs CPU-resident frames, not GPU surfaces)
	wantArgs := []string{"-hwaccel", "cuda", "-i", "/in/video.mp4", "-f", "framemd5", "-"}
	if !reflect.DeepEqual(call.Args, wantArgs) {
		t.Errorf("RunFrameMD5(useHWDecode=true) args =\n%v\nwant\n%v", call.Args, wantArgs)
	}
}

func TestRunFrameMD5_ArgConstruction_WithoutHWDecode(t *testing.T) {
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: sampleFrameMD5},
	}}
	_, err := RunFrameMD5(context.Background(), fr, "ffmpeg", false, "/in/video.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify exactly one call was made
	if len(fr.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(fr.Calls))
	}

	call := fr.Calls[0]
	if call.Name != "ffmpeg" {
		t.Errorf("expected ffmpeg, got %s", call.Name)
	}

	// Check that -hwaccel and -hwaccel_output_format are absent when useHWDecode=false
	wantArgs := []string{"-i", "/in/video.mp4", "-f", "framemd5", "-"}
	if !reflect.DeepEqual(call.Args, wantArgs) {
		t.Errorf("RunFrameMD5(useHWDecode=false) args =\n%v\nwant\n%v", call.Args, wantArgs)
	}
}

// Test 2: Failure propagation and short-circuit in Verify
func TestVerify_FailurePropagation_ShortCircuitsOnSrcError(t *testing.T) {
	testErr := errors.New("ffmpeg src decode failed")
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Err: testErr},
		// Note: dst response not needed because src should short-circuit
		{Stdout: sampleFrameMD5},
	}}

	ok, err := Verify(context.Background(), fr, "ffmpeg", false, "/in/corrupt.mp4", "/out/a.mp4")

	if ok {
		t.Error("expected Verify to return false on src error")
	}
	if err != testErr {
		t.Errorf("expected error %v, got %v", testErr, err)
	}

	// Verify that only the src call was made, not the dst call (short-circuit)
	if len(fr.Calls) != 1 {
		t.Errorf("expected 1 call (src only), got %d calls; short-circuit not working", len(fr.Calls))
	}
}

// Test 3: Empty checksums case (safety gap fix)
func TestVerify_FailsClosedOnEmptyChecksums(t *testing.T) {
	// Both calls return only header/comment lines, no actual checksum data
	emptyOutput := `#format: frame checksums
#version: 2
#hash: MD5
`
	fr := &xexec.FakeRunner{Responses: []xexec.FakeResponse{
		{Stdout: emptyOutput},
		{Stdout: emptyOutput},
	}}

	ok, err := Verify(context.Background(), fr, "ffmpeg", false, "/in/empty.mp4", "/out/empty.mp4")

	if ok {
		t.Error("expected Verify to return false for empty checksums (fail closed)")
	}
	if err == nil {
		t.Error("expected Verify to return non-nil error for empty checksums")
	}
	if err != nil && err.Error() != "no frame checksums produced for /in/empty.mp4, refusing to verify" {
		t.Errorf("unexpected error message: %v", err)
	}

	// Verify that both calls were attempted (not short-circuited on empty src)
	if len(fr.Calls) != 2 {
		t.Errorf("expected 2 calls (src and dst), got %d", len(fr.Calls))
	}
}
