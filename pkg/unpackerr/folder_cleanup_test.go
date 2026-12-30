package unpackerr

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golift.io/cnfg"
	"golift.io/xtractr"
)

const (
	polledArchive = "movie.zip"
	polledMovie   = "movie.mkv"
	polledDelay   = 200 * time.Millisecond
)

type polledCleanupTest struct {
	cfg     FolderConfig
	after   time.Duration
	replace bool // swap the archive while delete_after is pending.
	starts  int
	want    []string
}

// Moving files back and deleting them both change the folder, and the poller
// reports each change. Cleanup must still run, and only new content may extract.
func TestPolledMoveBackCleansUpOnce(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]polledCleanupTest{
		"delete both": {
			cfg: FolderConfig{DeleteFiles: true, DeleteOrig: true}, after: polledDelay, starts: 1,
		},
		"delete files": {
			cfg: FolderConfig{DeleteFiles: true}, after: polledDelay, starts: 1,
			want: []string{polledArchive},
		},
		"delete files without log": {
			cfg: FolderConfig{DeleteFiles: true, DisableLog: true}, after: polledDelay, starts: 1,
			want: []string{polledArchive},
		},
		"archive replaced before cleanup": {
			cfg: FolderConfig{DeleteFiles: true, DisableLog: true}, after: polledDelay, starts: 2, replace: true,
			want: []string{polledArchive},
		},
		"delete original": {
			cfg: FolderConfig{DeleteOrig: true}, after: polledDelay, starts: 1,
			want: []string{suffix + ".job.txt", polledMovie},
		},
		"delete nothing without log": {
			cfg: FolderConfig{DisableLog: true}, starts: 1,
			want: []string{polledMovie, polledArchive},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

func (test polledCleanupTest) run(t *testing.T) {
	t.Helper()

	cfg := test.cfg
	cfg.MoveBack = true
	cfg.DeleteAfter = &cnfg.Duration{Duration: test.after}

	unpack := newPolledUnpackerr(t, &cfg)
	job := dropPolledJob(t, cfg.Path)

	var extracted func()
	if test.replace {
		extracted = func() { writeMovieZip(t, filepath.Join(job, polledArchive), "director's cut") }
	}

	if starts := runPolledJob(t, unpack, job, extracted); starts != test.starts {
		t.Errorf("extracted %d times, want %d", starts, test.starts)
	}

	got := listFiles(job)
	slices.Sort(got)

	if !slices.Equal(got, test.want) {
		t.Errorf("files left %v, want %v", got, test.want)
	}
}

// newPolledUnpackerr polls a new watch path, which it sets on cfg.
func newPolledUnpackerr(t *testing.T, cfg *FolderConfig) *Unpackerr {
	t.Helper()

	cfg.Path = t.TempDir()
	cfg.Interval.Duration = 20 * time.Millisecond

	unpack := New()
	unpack.StartDelay.Duration = polledDelay
	unpack.Folder.Buffer = 100
	unpack.Xtractr = xtractr.NewQueue(&xtractr.Config{
		Parallel: 1,
		Suffix:   suffix,
		Logger:   unpack.Logger,
		FileMode: defaultFileMode,
		DirMode:  defaultDirMode,
	})

	t.Cleanup(func() { stopRescanQueue(unpack) })

	tracker, err := unpack.Folder.NewWatcher([]*FolderConfig{cfg}, unpack.Logger, updateChanBuf, suffix)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(tracker.Close)

	unpack.folders = tracker

	go tracker.WatchFSNotify()

	tracker.StartPollers()

	return unpack
}

// dropPolledJob moves a finished download into the watch path in one step.
func dropPolledJob(t *testing.T, watch string) string {
	t.Helper()

	staged := filepath.Join(t.TempDir(), "job")
	if err := os.Mkdir(staged, 0o750); err != nil {
		t.Fatal(err)
	}

	writeMovieZip(t, filepath.Join(staged, polledArchive), "movie")

	job := filepath.Join(watch, "job")
	if err := os.Rename(staged, job); err != nil {
		t.Fatal(err)
	}

	return job
}

// writeMovieZip writes an archive that also holds an empty folder.
func writeMovieZip(t *testing.T, path, data string) {
	t.Helper()

	zipped, err := buildZip(map[string][]byte{polledMovie: []byte(data), "empty/": nil})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, zipped, 0o600); err != nil {
		t.Fatal(err)
	}
}

// runPolledJob is the main loop for one watched folder. It returns how many
// extractions started, after giving a repeat enough time to show up.
// extracted runs once, after the first extraction finishes.
func runPolledJob(t *testing.T, unpack *Unpackerr, job string, extracted func()) int {
	t.Helper()

	var (
		starts  int
		settled <-chan time.Time
	)

	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()

	timeout := time.NewTimer(time.Minute)
	defer timeout.Stop()

	for {
		select {
		case now := <-tick.C:
			unpack.checkFolderStats(now)

			if item := unpack.Map[job]; settled == nil && item != nil && item.Status == DELETED {
				settled = time.After(5 * unpack.StartDelay.Duration)
			}
		case resp := <-unpack.folders.Updates:
			if !resp.Done {
				starts++
			}

			unpack.folderXtractrCallback(resp)

			if resp.Done && extracted != nil {
				extracted()

				extracted = nil
			}
		case event := <-unpack.folders.Events:
			unpack.processEvent(event, time.Now())
		case prog := <-unpack.progChan:
			unpack.handleProgress(prog)
		case req := <-unpack.delChan:
			unpack.deleteRequest(req)
		case <-settled:
			return starts
		case <-timeout.C:
			t.Fatal("timed out waiting for the folder cleanup")
		}
	}
}

// The record is lost in a restart, so cleanup rebuilds it from the restored lists.
func TestRestoredFolderFinishedAtCleanup(t *testing.T) {
	t.Parallel()

	cfg := &FolderConfig{MoveBack: true, DeleteFiles: true, DeleteAfter: &cnfg.Duration{Duration: time.Second}}
	unpack := newPolledUnpackerr(t, cfg)
	job := dropPolledJob(t, cfg.Path)
	movie := filepath.Join(job, polledMovie)
	subs := filepath.Join(job, "Subs")

	if err := os.Mkdir(subs, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{movie, filepath.Join(subs, "en.srt")} {
		if err := os.WriteFile(path, []byte("movie"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	item := &Extract{
		App: FolderString, Path: job, Status: EXTRACTED, Updated: now.Add(-time.Minute),
		PreFiles: preFilesFromKeys([]string{filepath.Join(job, polledArchive), subs}),
		Resp:     &xtractr.Response{NewFiles: []string{movie}},
	}
	unpack.Map[job] = item
	unpack.seedFolderTracker()
	unpack.checkFolderStats(now)
	unpack.deleteRequest(<-unpack.delChan)

	unpack.processEvent(&eventData{Config: cfg, Name: "job", File: job, Op: "w WRITE"}, now)

	if _, tracked := unpack.folders.Folders[job]; tracked {
		t.Fatal("cleanup of a restored folder started another extraction")
	}

	if got := listFiles(job); !slices.Equal(got, []string{filepath.Join("Subs", "en.srt"), polledArchive}) {
		t.Fatalf("files left %v", got)
	}
}
