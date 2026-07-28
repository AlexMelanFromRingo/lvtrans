package decision

import (
	"io"
	"os"
)

type Action string

const (
	ActionKeepTranscoded Action = "ok"
	ActionKeepOriginal   Action = "skipped-original-kept"
)

// Decide chooses whether to keep the transcoded output or fall back to the
// original bytes, based on size and the always-transcode override.
func Decide(alwaysTranscode bool, srcSize, dstSize int64) Action {
	if alwaysTranscode {
		return ActionKeepTranscoded
	}
	if dstSize > srcSize {
		return ActionKeepOriginal
	}
	return ActionKeepTranscoded
}

// Apply carries out the decision: for ActionKeepOriginal it replaces
// dstPath with a byte-for-byte copy of srcPath. For ActionKeepTranscoded
// it does nothing (dstPath already holds the transcoded result).
func Apply(action Action, srcPath, dstPath string) (err error) {
	if action != ActionKeepOriginal {
		return nil
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := src.Close(); err == nil {
			err = cerr
		}
	}()

	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := dst.Close(); err == nil {
			err = cerr
		}
	}()

	_, err = io.Copy(dst, src)
	return err
}
