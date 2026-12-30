package folders

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Unpackerr/unpackerr/pkg/extract"
	"golift.io/cnfg"
)

const testSuffix = "_unpackerred"

// polledJob returns a tracker for a polled watch path that holds job/movie.zip.
func polledJob(t *testing.T) (*Folders, *FolderConfig, string) {
	t.Helper()

	cfg := &FolderConfig{Path: t.TempDir(), MoveBack: true, Interval: cnfg.Duration{Duration: time.Minute}}

	tracker, err := WatchConfig{Buffer: 10}.NewWatcher([]*FolderConfig{cfg}, noopLogger{}, 10, testSuffix)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(tracker.Close)

	job := filepath.Join(cfg.Path, "job")
	if err := os.Mkdir(job, 0o750); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(job, "movie.zip"), "archive")

	return tracker, cfg, job
}

func writeTestFile(t *testing.T, path, data string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pollJob(tracker *Folders, cfg *FolderConfig, job string) bool {
	tracker.ProcessEvent(&Event{Config: cfg, Name: "job", File: job, Op: "w WRITE"}, time.Now())

	_, tracked := tracker.Folders[job]

	return tracked
}

func TestExtractLogKeepsStartedFolder(t *testing.T) {
	t.Parallel()

	for status, want := range map[extract.Status]bool{
		extract.WAITING:       false,
		extract.QUEUED:        true,
		extract.EXTRACTING:    true,
		extract.EXTRACTED:     true,
		extract.EXTRACTFAILED: true,
	} {
		tracker, cfg, job := polledJob(t)
		if !pollJob(tracker, cfg, job) {
			t.Fatal("new folder not tracked")
		}

		tracker.Folders[job].Status = status
		writeTestFile(t, filepath.Join(job, testSuffix+".job.txt"), "log")

		if got := pollJob(tracker, cfg, job); got != want {
			t.Errorf("status %s: tracked %v, want %v", status, got, want)
		}
	}
}

func TestFinishedFolderIgnoresOwnChanges(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	archive := filepath.Join(job, "movie.zip")
	movie := filepath.Join(job, "movie.mkv")
	nested := filepath.Join(job, "Subs", "en.srt")

	tracker.Snapshot(job)

	for _, dir := range []string{filepath.Dir(nested), filepath.Join(job, "empty")} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	writeTestFile(t, movie, "movie")
	writeTestFile(t, nested, "subs")
	tracker.Finish(job, []string{movie, filepath.Dir(nested)}) // xtractr does not list what is in a folder.

	if pollJob(tracker, cfg, job) {
		t.Fatal("extracted files started a new item")
	}

	for _, path := range []string{movie, nested, archive} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}

		if pollJob(tracker, cfg, job) {
			t.Fatalf("deleting %s started a new item", path)
		}
	}
}

func TestFinishedFolderTracksNewContent(t *testing.T) {
	t.Parallel()

	write := func(name, data string) func(*testing.T, string) {
		return func(t *testing.T, job string) {
			t.Helper()
			writeTestFile(t, filepath.Join(job, name), data)
		}
	}

	for name, test := range map[string]struct {
		change func(t *testing.T, job string)
		during bool // change the folder before the extraction finishes.
	}{
		"new file":                  {change: write("second.zip", "archive")},
		"new file in known folder":  {change: write("Subs/second.zip", "archive")},
		"replaced archive":          {change: write("movie.zip", "another archive")},
		"new file during extract":   {change: write("second.zip", "archive"), during: true},
		"archive replaced meantime": {change: write("movie.zip", "another archive"), during: true},
		"new folder": {change: func(t *testing.T, job string) {
			t.Helper()

			if err := os.Mkdir(filepath.Join(job, "second"), 0o750); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tracker, cfg, job := polledJob(t)
			if err := os.Mkdir(filepath.Join(job, "Subs"), 0o750); err != nil {
				t.Fatal(err)
			}

			tracker.Snapshot(job)

			if test.during {
				test.change(t, job)
			}

			tracker.Finish(job, nil)

			if !test.during {
				test.change(t, job)
			}

			if !pollJob(tracker, cfg, job) {
				t.Fatal("new content was ignored")
			}

			if len(tracker.records) != 0 {
				t.Fatal("record kept for a tracked folder")
			}
		})
	}
}

// The log marks a folder as done. Anything added next to it, like artwork, must
// not extract the archives again.
func TestExtractLogStillHidesNewContent(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	logFile := filepath.Join(job, testSuffix+".job.txt")

	tracker.Snapshot(job)
	writeTestFile(t, logFile, "log")
	tracker.Finish(job, []string{logFile})
	writeTestFile(t, filepath.Join(job, "poster.jpg"), "image")

	if pollJob(tracker, cfg, job) {
		t.Fatal("folder with an extract log was tracked again")
	}
}

func TestUnfinishedFolderIsTracked(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	tracker.Snapshot(job)

	if tracker.Finished(job) || !pollJob(tracker, cfg, job) {
		t.Fatal("a folder whose extraction did not finish was ignored")
	}
}

func TestFinishedFolderForgottenWhenRemoved(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	tracker.Snapshot(job)
	tracker.Finish(job, nil)

	if err := os.RemoveAll(job); err != nil {
		t.Fatal(err)
	}

	if pollJob(tracker, cfg, job) || len(tracker.records) != 0 {
		t.Fatal("removed folder still remembered")
	}
}

func TestRecordFollowsLinkedFolder(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	target := filepath.Join(t.TempDir(), "job")

	if err := os.Rename(job, target); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, job); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	tracker.Snapshot(job)
	tracker.Finish(job, nil)

	if pollJob(tracker, cfg, job) {
		t.Fatal("unchanged folder was tracked")
	}

	writeTestFile(t, filepath.Join(target, "second.zip"), "archive")

	if !pollJob(tracker, cfg, job) {
		t.Fatal("new content in a linked folder was ignored")
	}
}

func TestRecordCoversArchiveFile(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	archive := job + ".zip"
	poll := func() bool {
		tracker.ProcessEvent(&Event{Config: cfg, Name: "job.zip", File: archive, Op: "w CREATE"}, time.Now())

		_, tracked := tracker.Folders[archive]

		return tracked
	}

	writeTestFile(t, archive, "archive")
	tracker.Snapshot(archive)
	tracker.Finish(archive, []string{filepath.Join(cfg.Path, "movie.mkv")})

	if poll() {
		t.Fatal("extracted archive was tracked again")
	}

	writeTestFile(t, archive, "another archive")

	if !poll() {
		t.Fatal("replaced archive was ignored")
	}
}

func TestDroppedFolderIsNotTrackedAgain(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	tracker.Done(job) // restored after a restart, so there is no snapshot.

	if pollJob(tracker, cfg, job) {
		t.Fatal("dropped folder without a snapshot was tracked again")
	}

	tracker.Snapshot(job)
	writeTestFile(t, filepath.Join(job, "partial.mkv"), "movie")
	tracker.AddExtracted(job, []string{filepath.Join(job, "partial.mkv")})

	if tracker.Finished(job) {
		t.Fatal("extracted files alone must not finish a folder")
	}

	tracker.Done(job)

	if pollJob(tracker, cfg, job) {
		t.Fatal("dropped folder was tracked again")
	}

	tracker.Deleted(job) // the delete failed.

	if pollJob(tracker, cfg, job) {
		t.Fatal("folder that could not be deleted was tracked again")
	}

	if err := os.RemoveAll(job); err != nil {
		t.Fatal(err)
	}

	tracker.Deleted(job)

	if tracker.Finished(job) {
		t.Fatal("deleted folder is still recorded")
	}
}
