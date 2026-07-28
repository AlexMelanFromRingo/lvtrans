package prober

import (
	"context"
	"testing"

	"lvtrans/internal/xexec"
)

const sampleProbeJSON = `{
    "streams": [
        {
            "index": 0,
            "codec_type": "video",
            "codec_name": "h264",
            "width": 1920,
            "height": 1080,
            "r_frame_rate": "30000/1001",
            "pix_fmt": "yuv420p",
            "bit_rate": "8000000"
        },
        {
            "index": 1,
            "codec_type": "audio",
            "codec_name": "aac",
            "bit_rate": "192000"
        }
    ],
    "format": {
        "format_name": "mov,mp4,m4a,3gp,3g2,mj2"
    }
}`

func TestParseProbeJSON(t *testing.T) {
	info, err := ParseProbeJSON([]byte(sampleProbeJSON))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.FormatName != "mov,mp4,m4a,3gp,3g2,mj2" {
		t.Errorf("FormatName = %q", info.FormatName)
	}
	if len(info.Streams) != 2 {
		t.Fatalf("len(Streams) = %d, want 2", len(info.Streams))
	}
	v, ok := info.VideoStream()
	if !ok {
		t.Fatal("expected a video stream")
	}
	if v.Width != 1920 || v.Height != 1080 {
		t.Errorf("video dims = %dx%d, want 1920x1080", v.Width, v.Height)
	}
	if v.RFrameRate != "30000/1001" {
		t.Errorf("RFrameRate = %q", v.RFrameRate)
	}
	if v.PixFmt != "yuv420p" {
		t.Errorf("PixFmt = %q", v.PixFmt)
	}
}

// TestParseProbeJSON_SkipsAttachedPictureStream covers files that carry
// embedded cover art: ffprobe reports the still image as codec_type "video"
// (usually as stream 0), and picking it would compare the real output
// against a thumbnail and try to NVENC-encode a JPEG.
func TestParseProbeJSON_SkipsAttachedPictureStream(t *testing.T) {
	const coverArtProbeJSON = `{
	    "streams": [
	        {
	            "index": 0,
	            "codec_type": "video",
	            "codec_name": "mjpeg",
	            "width": 600,
	            "height": 600,
	            "r_frame_rate": "90000/1",
	            "pix_fmt": "yuvj420p",
	            "disposition": {"default": 0, "attached_pic": 1}
	        },
	        {
	            "index": 1,
	            "codec_type": "video",
	            "codec_name": "h264",
	            "width": 1920,
	            "height": 1080,
	            "r_frame_rate": "24000/1001",
	            "pix_fmt": "yuv420p",
	            "disposition": {"default": 1, "attached_pic": 0}
	        },
	        {
	            "index": 2,
	            "codec_type": "audio",
	            "codec_name": "aac"
	        }
	    ],
	    "format": {"format_name": "matroska,webm"}
	}`

	info, err := ParseProbeJSON([]byte(coverArtProbeJSON))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !info.Streams[0].AttachedPic {
		t.Error("stream 0 should be flagged as an attached picture")
	}
	if info.Streams[1].AttachedPic {
		t.Error("stream 1 (the real video track) should not be flagged as an attached picture")
	}

	v, ok := info.VideoStream()
	if !ok {
		t.Fatal("expected a video stream")
	}
	if v.Index != 1 || v.CodecName != "h264" {
		t.Fatalf("VideoStream() = index %d (%s), want index 1 (h264) -- the cover art must be skipped", v.Index, v.CodecName)
	}
	if v.Width != 1920 || v.Height != 1080 {
		t.Errorf("video dims = %dx%d, want 1920x1080", v.Width, v.Height)
	}
}

// TestParseProbeJSON_OnlyAttachedPictureIsNotAVideoStream: a file whose only
// "video" stream is cover art (e.g. an audio file with album art) has no
// usable video track at all.
func TestParseProbeJSON_OnlyAttachedPictureIsNotAVideoStream(t *testing.T) {
	info, err := ParseProbeJSON([]byte(`{"streams":[{"index":0,"codec_type":"video","codec_name":"png","disposition":{"attached_pic":1}},{"index":1,"codec_type":"audio","codec_name":"flac"}],"format":{"format_name":"flac"}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v, ok := info.VideoStream(); ok {
		t.Fatalf("expected no usable video stream, got %+v", v)
	}
}

func TestParseProbeJSON_NoVideoStream(t *testing.T) {
	info, err := ParseProbeJSON([]byte(`{"streams":[{"index":0,"codec_type":"audio","codec_name":"aac"}],"format":{"format_name":"wav"}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := info.VideoStream(); ok {
		t.Fatal("expected no video stream")
	}
}

func TestParseProbeJSON_InvalidJSON(t *testing.T) {
	info, err := ParseProbeJSON([]byte("not valid json"))
	if err == nil {
		t.Fatal("expected error for invalid JSON, got nil")
	}
	// Verify that MediaInfo is a safe zero value
	if info.FormatName != "" || len(info.Streams) != 0 {
		t.Error("expected zero value MediaInfo, got partially populated struct")
	}
}

func TestProbe_InvokesFFprobeAndParses(t *testing.T) {
	fr := &xexec.FakeRunner{
		Responses: []xexec.FakeResponse{
			{Stdout: sampleProbeJSON},
		},
	}

	info, err := Probe(context.Background(), fr, "ffprobe", "/videos/in/movie.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(info.Streams) != 2 {
		t.Fatalf("len(Streams) = %d, want 2", len(info.Streams))
	}

	if len(fr.Calls) != 1 {
		t.Fatalf("len(Calls) = %d, want 1", len(fr.Calls))
	}
	call := fr.Calls[0]
	if call.Name != "ffprobe" {
		t.Errorf("Name = %q, want ffprobe", call.Name)
	}
	lastArg := call.Args[len(call.Args)-1]
	if lastArg != "/videos/in/movie.mp4" {
		t.Errorf("last arg = %q, want the file path", lastArg)
	}
}

func TestProbe_PropagatesRunnerError(t *testing.T) {
	fr := &xexec.FakeRunner{
		Responses: []xexec.FakeResponse{
			{Stderr: "no such file", Err: errFake("exit status 1")},
		},
	}
	_, err := Probe(context.Background(), fr, "ffprobe", "/missing.mp4")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
func errFake(msg string) error  { return fakeErr(msg) }
