package prober

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"lvtrans/internal/xexec"
)

type StreamInfo struct {
	Index      int
	CodecType  string
	CodecName  string
	Width      int
	Height     int
	RFrameRate string
	PixFmt     string
	BitRate    string
	// AttachedPic marks a "video" stream that is really embedded cover art
	// (a still image), not a video track.
	AttachedPic bool
}

type MediaInfo struct {
	FormatName string
	Streams    []StreamInfo
}

// VideoStream returns the first real video track. Attached-picture streams
// (cover art embedded as a single mjpeg/png frame) also report
// codec_type "video" and often come first, so they are skipped: treating a
// thumbnail as the video track would cross-check resolution/fps against a
// still image and point the encoder at a JPEG.
func (m MediaInfo) VideoStream() (StreamInfo, bool) {
	for _, s := range m.Streams {
		if s.CodecType == "video" && !s.AttachedPic {
			return s, true
		}
	}
	return StreamInfo{}, false
}

type rawDisposition struct {
	AttachedPic int `json:"attached_pic"`
}

type rawStream struct {
	Index       int            `json:"index"`
	CodecType   string         `json:"codec_type"`
	CodecName   string         `json:"codec_name"`
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	RFrameRate  string         `json:"r_frame_rate"`
	PixFmt      string         `json:"pix_fmt"`
	BitRate     string         `json:"bit_rate"`
	Disposition rawDisposition `json:"disposition"`
}

type rawFormat struct {
	FormatName string `json:"format_name"`
}

type rawProbe struct {
	Streams []rawStream `json:"streams"`
	Format  rawFormat   `json:"format"`
}

func ParseProbeJSON(data []byte) (MediaInfo, error) {
	var raw rawProbe
	if err := json.Unmarshal(data, &raw); err != nil {
		return MediaInfo{}, fmt.Errorf("parse ffprobe json: %w", err)
	}

	info := MediaInfo{FormatName: raw.Format.FormatName}
	for _, s := range raw.Streams {
		info.Streams = append(info.Streams, StreamInfo{
			Index:       s.Index,
			CodecType:   s.CodecType,
			CodecName:   s.CodecName,
			Width:       s.Width,
			Height:      s.Height,
			RFrameRate:  s.RFrameRate,
			PixFmt:      s.PixFmt,
			BitRate:     s.BitRate,
			AttachedPic: s.Disposition.AttachedPic == 1,
		})
	}
	return info, nil
}

func Probe(ctx context.Context, r xexec.Runner, ffprobePath, filePath string) (MediaInfo, error) {
	args := []string{
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		filePath,
	}
	var out, errBuf bytes.Buffer
	if err := r.Run(ctx, ffprobePath, args, &out, &errBuf); err != nil {
		return MediaInfo{}, fmt.Errorf("ffprobe failed: %w: %s", err, errBuf.String())
	}
	return ParseProbeJSON(out.Bytes())
}
