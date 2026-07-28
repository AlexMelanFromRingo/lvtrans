package report

import (
	"encoding/json"
	"os"
	"time"
)

type FileRecord struct {
	RelPath string `json:"rel_path"`
	// DstRelPath is where the kept output actually lives, relative to the
	// output root. It usually equals RelPath, but differs when a muxer
	// retry changed the container extension (e.g. "a.mp4" -> "a.mkv").
	DstRelPath string    `json:"dst_rel_path"`
	Status     string    `json:"status"`
	SrcSize    int64     `json:"src_size"`
	DstSize    int64     `json:"dst_size"`
	SrcModTime time.Time `json:"src_mod_time"`
	UsedHW     bool      `json:"used_hw"`
	Codec      string    `json:"codec"`
	// AlwaysTranscode records the -always-transcode setting this record was
	// produced under, so a later run with a different setting reprocesses.
	AlwaysTranscode bool `json:"always_transcode"`
	// Verified is true only when lossless verification actually ran and
	// passed for this record.
	Verified   bool   `json:"verified"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	FrameRate  string `json:"frame_rate,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

type Report struct {
	GeneratedAt time.Time    `json:"generated_at"`
	Files       []FileRecord `json:"files"`
}

// Load reads a previous report from path. A missing file is not an error:
// it returns (nil, nil), meaning "no prior report to resume from".
func Load(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func Save(path string, r *Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Lookup returns the record for relPath from a previous run, if any. A nil
// report (no prior run) never has a record.
func (r *Report) Lookup(relPath string) (FileRecord, bool) {
	if r == nil {
		return FileRecord{}, false
	}
	for _, f := range r.Files {
		if f.RelPath == relPath {
			return f, true
		}
	}
	return FileRecord{}, false
}

// ShouldSkip reports whether relPath was already successfully processed in a
// previous run under settings equivalent to the current run's: same source
// size and modification time, same target codec, same -always-transcode
// setting, and (when the current run verifies) already verified.
//
// "ok", "skipped-original-kept", and "skipped-already-done" are all
// skip-eligible: they represent a file already in a known-good state from a
// prior run. "skipped-already-done" must stay in this whitelist (not just
// "ok"/"skipped-original-kept") or a resumed run that itself only ever skips
// files will flip-flop between skipping and fully re-transcoding on
// alternating runs, since each skip writes a fresh "skipped-already-done"
// record that the next run's ShouldSkip must also recognize. "failed"
// remains the only non-skippable terminal status.
//
// The config comparisons exist because the output on disk is only valid for
// the settings that produced it: resuming with -codec h264 over an HEVC
// output, or with -always-transcode flipped, would otherwise silently keep
// (and then mislabel) the old output. requireVerify is asymmetric on
// purpose: a verifying run must not trust an unverified record, but a
// non-verifying run may happily skip a previously verified one.
func (r *Report) ShouldSkip(relPath string, srcSize int64, srcModTime time.Time, codec string, alwaysTranscode bool, requireVerify bool) bool {
	rec, ok := r.Lookup(relPath)
	if !ok {
		return false
	}
	switch rec.Status {
	case "ok", "skipped-original-kept", "skipped-already-done":
		// skip-eligible
	default:
		return false
	}
	if rec.SrcSize != srcSize || !rec.SrcModTime.Equal(srcModTime) {
		return false
	}
	if rec.Codec != codec || rec.AlwaysTranscode != alwaysTranscode {
		return false
	}
	if requireVerify && !rec.Verified {
		return false
	}
	return true
}
