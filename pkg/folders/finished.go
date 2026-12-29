package folders

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// entryStamp identifies one top-level entry of a finished folder.
type entryStamp struct {
	dir     bool
	size    int64
	modTime time.Time
}

func newEntryStamp(info os.FileInfo) entryStamp {
	if info.IsDir() {
		return entryStamp{dir: true} // our own deletes change a folder's size and time.
	}

	return entryStamp{size: info.Size(), modTime: info.ModTime()}
}

// Finish remembers what a polled folder holds when its extraction is done. The
// poller reports the folder again when files are moved back into it or deleted
// from it, and those events must not start another extraction.
// known is every path that was there before extraction, or was extracted.
// Anything else in the folder is left out, so the next event tracks it.
func (f *Folders) Finish(dirPath string, known []string) {
	if f.pollerFor(dirPath) == nil {
		return
	}

	// A watched archive file has no entries, and Windows lists a file as empty.
	if info, err := os.Stat(dirPath); err != nil || !info.IsDir() {
		return
	}

	entries := make(map[string]entryStamp)

	for _, path := range known {
		rel, err := filepath.Rel(dirPath, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}

		name, _, _ := strings.Cut(rel, string(filepath.Separator))
		if _, ok := entries[name]; ok {
			continue
		}

		if info, err := os.Lstat(filepath.Join(dirPath, name)); err == nil {
			entries[name] = newEntryStamp(info)
		}
	}

	if f.finished == nil {
		f.finished = make(map[string]map[string]entryStamp)
	}

	f.finished[dirPath] = entries
}

// nothingNew is true when a finished folder only holds entries Finish recorded.
// Missing entries are fine: delete_files and delete_original remove them.
func (f *Folders) nothingNew(dirPath string) bool {
	known, ok := f.finished[dirPath]
	if !ok {
		return false
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return false
	}

	for _, entry := range entries {
		stamp, ok := known[entry.Name()]
		if !ok {
			return false
		}

		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue // deleted since ReadDir.
		}

		if err != nil {
			return false
		}

		if got := newEntryStamp(info); got.dir != stamp.dir || got.size != stamp.size ||
			!got.modTime.Equal(stamp.modTime) {
			return false
		}
	}

	return true
}
