package folders

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

// folderRecord is what a polled item held when it was extracted.
// Keys are slash paths relative to the folder. A watched archive file has one, ".".
type folderRecord struct {
	entries map[string]entryStamp
	done    bool // set by Done. Until then, the record hides no events.
}

// entryStamp tells a replaced file from the one that was extracted.
type entryStamp struct {
	dir     bool
	size    int64
	modTime time.Time
}

func newEntryStamp(info fs.FileInfo) entryStamp {
	if info.IsDir() {
		return entryStamp{dir: true} // our own deletes change a folder's size and time.
	}

	return entryStamp{size: info.Size(), modTime: info.ModTime()}
}

func (s entryStamp) same(other entryStamp) bool {
	return s.dir == other.dir && s.size == other.size && s.modTime.Equal(other.modTime)
}

// Snapshot records a polled item right before it is extracted.
//
// The poller reports an item again after Remove, and when files are moved back into
// it or deleted from it. The record lets ProcessEvent tell those events, which must
// not start another extraction, from new content.
func (f *Folders) Snapshot(dirPath string) {
	delete(f.records, dirPath)

	if f.pollerFor(dirPath) == nil {
		return
	}

	entries := make(map[string]entryStamp)

	err := walkFolder(dirPath, func(name string, stamp entryStamp) bool {
		entries[name] = stamp
		return true
	})
	if err != nil {
		f.Debugf("Folder: Cannot record contents of '%s': %v", dirPath, err)
		return
	}

	f.setRecord(dirPath, &folderRecord{entries: entries})
}

// Finish records what an extraction produced, and marks the item as done.
func (f *Folders) Finish(dirPath string, extracted []string) {
	f.AddExtracted(dirPath, extracted)
	f.Done(dirPath)
}

// AddExtracted adds extracted files and folders to the record. A folder includes
// everything inside it, because xtractr does not list that.
// Files that are in neither list arrived during the extraction and count as new.
func (f *Folders) AddExtracted(dirPath string, extracted []string) {
	if f.pollerFor(dirPath) == nil {
		return
	}

	record := f.records[dirPath]
	if record == nil {
		record = &folderRecord{entries: make(map[string]entryStamp)}
	}

	ours := make(map[string]struct{}, len(extracted))

	for _, file := range extracted {
		if rel, err := filepath.Rel(dirPath, file); err == nil {
			ours[filepath.ToSlash(rel)] = struct{}{}
		}
	}

	err := walkFolder(dirPath, func(name string, stamp entryStamp) bool {
		// Extracted folders are not always listed. What is inside them still counts.
		if stamp.dir || listed(ours, name) {
			record.entries[name] = stamp
		}

		return true
	})
	if err != nil {
		f.Debugf("Folder: Cannot record contents of '%s': %v", dirPath, err)
		delete(f.records, dirPath)

		return
	}

	f.setRecord(dirPath, record)
}

// listed is true when names has name, or a folder that name is in.
func listed(names map[string]struct{}, name string) bool {
	for {
		if _, ok := names[name]; ok {
			return true
		}

		if name == "." {
			return false
		}

		name = path.Dir(name)
	}
}

// Done keeps the recorded contents from being picked up again. Use it when an item
// is dropped. An item restored after a restart has no record, so it gets one here.
func (f *Folders) Done(dirPath string) {
	if f.records[dirPath] == nil {
		f.Snapshot(dirPath)
	}

	if record := f.records[dirPath]; record != nil {
		record.done = true
	}
}

// Deleted drops the record of an item after it was deleted. The poller may never
// report the delete, and the same item can show up again later.
// An item that could not be deleted keeps its record, or it would extract again.
func (f *Folders) Deleted(dirPath string) {
	if _, err := os.Stat(dirPath); !errors.Is(err, fs.ErrNotExist) {
		return
	}

	f.Remove(dirPath) // or the poller compares a new copy to the deleted one.
	delete(f.records, dirPath)
}

// Finished is true when this item is done and its contents are recorded.
func (f *Folders) Finished(dirPath string) bool {
	record := f.records[dirPath]

	return record != nil && record.done
}

func (f *Folders) setRecord(dirPath string, record *folderRecord) {
	if f.records == nil {
		f.records = make(map[string]*folderRecord)
	}

	f.records[dirPath] = record
}

// nothingNew is true when a finished item holds only recorded entries.
// Missing entries are fine: delete_files and delete_original remove them.
func (f *Folders) nothingNew(dirPath string) bool {
	if !f.Finished(dirPath) {
		return false
	}

	entries := f.records[dirPath].entries
	known := true

	err := walkFolder(dirPath, func(name string, stamp entryStamp) bool {
		have, ok := entries[name]
		known = ok && have.same(stamp)

		return known
	})

	return err == nil && known
}

// walkFolder calls visit for everything inside dirPath until visit returns false.
// Entries deleted during the walk are skipped. A file is visited as ".".
func walkFolder(dirPath string, visit func(name string, stamp entryStamp) bool) error {
	info, err := os.Stat(dirPath)
	if err != nil {
		return fmt.Errorf("os.Stat: %w", err)
	}

	if !info.IsDir() {
		visit(".", newEntryStamp(info))
		return nil
	}

	// DirFS follows dirPath when it is a symlink. filepath.WalkDir does not.
	err = fs.WalkDir(os.DirFS(dirPath), ".", func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil || name == "." {
			return err
		}

		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}

		if !visit(name, newEntryStamp(info)) {
			return fs.SkipAll
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("walking folder: %w", err)
	}

	return nil
}
