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

	if err := os.Mkdir(filepath.Dir(nested), 0o750); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, movie, "movie")
	writeTestFile(t, nested, "subs")
	tracker.Finish(job, []string{archive, movie, nested, cfg.Path, job})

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

	for name, change := range map[string]func(t *testing.T, job string){
		"new file": func(t *testing.T, job string) {
			t.Helper()
			writeTestFile(t, filepath.Join(job, "second.zip"), "archive")
		},
		"new folder": func(t *testing.T, job string) {
			t.Helper()

			if err := os.Mkdir(filepath.Join(job, "second"), 0o750); err != nil {
				t.Fatal(err)
			}
		},
		"replaced archive": func(t *testing.T, job string) {
			t.Helper()
			writeTestFile(t, filepath.Join(job, "movie.zip"), "another archive")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tracker, cfg, job := polledJob(t)
			tracker.Finish(job, []string{filepath.Join(job, "movie.zip")})
			change(t, job)

			if !pollJob(tracker, cfg, job) {
				t.Fatal("new content was ignored")
			}

			if len(tracker.finished) != 0 {
				t.Fatal("finished entries kept for a tracked folder")
			}
		})
	}
}

func TestFinishedFolderForgottenWhenRemoved(t *testing.T) {
	t.Parallel()

	tracker, cfg, job := polledJob(t)
	tracker.Finish(job, []string{filepath.Join(job, "movie.zip")})

	if err := os.RemoveAll(job); err != nil {
		t.Fatal(err)
	}

	if pollJob(tracker, cfg, job) || len(tracker.finished) != 0 {
		t.Fatal("removed folder still remembered")
	}
}

func TestFinishSkipsArchiveFiles(t *testing.T) {
	t.Parallel()

	tracker, _, job := polledJob(t)
	archive := filepath.Join(job, "movie.zip")
	tracker.Finish(archive, []string{archive})

	if len(tracker.finished) != 0 {
		t.Fatal("a watched archive file must not be remembered as a folder")
	}
}
