package xexec

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestFakeRunner_RecordsCallsAndReturnsQueuedResponses(t *testing.T) {
	fr := &FakeRunner{
		Responses: []FakeResponse{
			{Stdout: "first-out", Stderr: "first-err", Err: nil},
			{Err: errors.New("boom")},
		},
	}

	var out, errBuf bytes.Buffer
	err := fr.Run(context.Background(), "ffmpeg", []string{"-i", "a.mp4"}, &out, &errBuf)
	if err != nil {
		t.Fatalf("first call: unexpected error %v", err)
	}
	if out.String() != "first-out" {
		t.Errorf("stdout = %q, want first-out", out.String())
	}
	if errBuf.String() != "first-err" {
		t.Errorf("stderr = %q, want first-err", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	err = fr.Run(context.Background(), "ffmpeg", []string{"-i", "b.mp4"}, &out, &errBuf)
	if err == nil || err.Error() != "boom" {
		t.Fatalf("second call: err = %v, want boom", err)
	}

	if len(fr.Calls) != 2 {
		t.Fatalf("len(Calls) = %d, want 2", len(fr.Calls))
	}
	if fr.Calls[0].Name != "ffmpeg" || fr.Calls[0].Args[0] != "-i" || fr.Calls[0].Args[1] != "a.mp4" {
		t.Errorf("Calls[0] = %+v, unexpected", fr.Calls[0])
	}
	if fr.Calls[1].Args[1] != "b.mp4" {
		t.Errorf("Calls[1] = %+v, unexpected", fr.Calls[1])
	}
}
