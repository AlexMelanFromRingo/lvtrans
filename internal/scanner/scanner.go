package scanner

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

type VideoFile struct {
	AbsPath string
	RelPath string
}

var DefaultExtensions = map[string]bool{
	".mp4":  true,
	".mkv":  true,
	".mov":  true,
	".avi":  true,
	".webm": true,
	".m4v":  true,
	".ts":   true,
	".mxf":  true,
}

// Scan walks root recursively and returns every file whose extension is in
// extensions, sorted by relative path. AbsPath is always absolute: these
// paths are handed to ffmpeg as arguments, and a relative one could resolve
// to something that looks like a flag.
func Scan(root string, extensions map[string]bool) ([]VideoFile, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	var files []VideoFile
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !extensions[ext] {
			return nil
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		files = append(files, VideoFile{AbsPath: path, RelPath: rel})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, nil
}
