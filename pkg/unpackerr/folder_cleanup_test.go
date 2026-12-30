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
	polledSubs    = "Subs" + string(filepath.Separator) + "en.srt"
	polledDelay   = 200 * time.Millisecond
)

type polledCleanupTest struct {
	cfg     FolderConfig
	after   time.Duration
	replace bool // swap the archive while delete_after is pending.
	pickups int
	want    []string
}

// Moving files back and deleting them both change the folder, and the poller
// reports each change. Cleanup must still run, and only new content may extract.
func TestPolledMoveBackCleansUpOnce(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]polledCleanupTest{
		"delete both": {
			cfg: FolderConfig{DeleteFiles: true, DeleteOrig: true}, after: polledDelay, pickups: 1,
		},
		"delete files": {
			cfg: FolderConfig{DeleteFiles: true}, after: polledDelay, pickups: 1,
			want: []string{polledArchive},
		},
		"delete files without log": {
			cfg: FolderConfig{DeleteFiles: true, DisableLog: true}, after: polledDelay, pickups: 1,
			want: []string{polledArchive},
		},
		"archive replaced before cleanup": {
			cfg: FolderConfig{DeleteFiles: true, DisableLog: true}, after: polledDelay, pickups: 2, replace: true,
			want: []string{polledArchive},
		},
		"delete original": {
			cfg: FolderConfig{DeleteOrig: true}, after: polledDelay, pickups: 1,
			want: []string{polledSubs, suffix + ".job.txt", polledMovie},
		},
		"delete original without log": {
			cfg: FolderConfig{DeleteOrig: true, DisableLog: true}, after: polledDelay, pickups: 1,
			want: []string{polledSubs, polledMovie},
		},
		"delete nothing without log": {
			cfg: FolderConfig{DisableLog: true}, pickups: 1,
			want: []string{polledSubs, polledMovie, polledArchive},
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
		extracted = func() {
			if err := os.WriteFile(filepath.Join(job, polledArchive), movieZip(t, "director's cut"), 0o600); err != nil {
				t.Error(err)
			}
		}
	}

	if pickups := runPolledJob(t, unpack, job, extracted); pickups != test.pickups {
		t.Errorf("picked up %d times, want %d", pickups, test.pickups)
	}

	got := listFiles(job)
	slices.Sort(got)

	if !slices.Equal(got, test.want) {
		t.Errorf("files left %v, want %v", got, test.want)
	}
}

// The poller reports an item as new after its watch is removed. An item that is
// done before that poll must not be picked up again.
func TestPolledItemIsPickedUpOnce(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		cfg   FolderConfig
		after time.Duration
		drop  func(t *testing.T, watch string) string
	}{
		"folder":                 {drop: dropPolledJob},
		"folder with cleanup":    {drop: dropPolledJob, cfg: FolderConfig{DeleteFiles: true}, after: polledDelay / 4},
		"archive file":           {drop: dropPolledArchive},
		"broken archive":         {drop: dropBrokenJob},
		"no archives":            {drop: dropEmptyJob},
		"no archives skip_empty": {drop: dropEmptyJob, cfg: FolderConfig{SkipEmpty: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := test.cfg
			cfg.DeleteAfter = &cnfg.Duration{Duration: test.after}
			cfg.Interval.Duration = 5 * polledDelay

			unpack := newPolledUnpackerr(t, &cfg)

			if pickups := runPolledJob(t, unpack, test.drop(t, cfg.Path), nil); pickups != 1 {
				t.Errorf("picked up %d times, want 1", pickups)
			}
		})
	}
}

// newPolledUnpackerr polls a new watch path, which it sets on cfg.
func newPolledUnpackerr(t *testing.T, cfg *FolderConfig) *Unpackerr {
	t.Helper()

	cfg.Path = t.TempDir()

	if cfg.Interval.Duration == 0 {
		cfg.Interval.Duration = 20 * time.Millisecond
	}

	unpack := New()
	unpack.StartDelay.Duration = polledDelay
	unpack.RetryDelay.Duration = polledDelay / 4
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

func dropPolledJob(t *testing.T, watch string) string {
	t.Helper()

	return dropJob(t, watch, polledArchive, movieZip(t, "movie"))
}

func dropBrokenJob(t *testing.T, watch string) string {
	t.Helper()

	return dropJob(t, watch, polledArchive, []byte("not a zip file"))
}

func dropEmptyJob(t *testing.T, watch string) string {
	t.Helper()

	return dropJob(t, watch, "readme.txt", []byte("no archives"))
}

func dropPolledArchive(t *testing.T, watch string) string {
	t.Helper()

	archive := filepath.Join(watch, polledArchive)
	if err := os.WriteFile(archive, movieZip(t, "movie"), 0o600); err != nil {
		t.Fatal(err)
	}

	return archive
}

// dropJob moves a finished download with one file into the watch path in one step.
func dropJob(t *testing.T, watch, name string, data []byte) string {
	t.Helper()

	staged := filepath.Join(t.TempDir(), "job")
	if err := os.Mkdir(staged, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(staged, name), data, 0o600); err != nil {
		t.Fatal(err)
	}

	job := filepath.Join(watch, "job")
	if err := os.Rename(staged, job); err != nil {
		t.Fatal(err)
	}

	return job
}

// movieZip returns an archive that also holds a subtitle in a folder, and an empty folder.
func movieZip(t *testing.T, data string) []byte {
	t.Helper()

	zipped, err := buildZip(map[string][]byte{
		polledMovie: []byte(data), filepath.ToSlash(polledSubs): []byte("subs"), "empty/": nil,
	})
	if err != nil {
		t.Fatal(err)
	}

	return zipped
}

// runPolledJob is the main loop for one watched item. It returns how often the
// item was picked up, after giving a repeat enough time to show up.
// extracted runs once, after the first extraction finishes.
func runPolledJob(t *testing.T, unpack *Unpackerr, job string, extracted func()) int {
	t.Helper()

	var (
		pickups int
		tracked bool
		settled <-chan time.Time
	)

	settle := unpack.folders.Config[0].Interval.Duration + 5*polledDelay

	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()

	timeout := time.NewTimer(time.Minute)
	defer timeout.Stop()

	for {
		select {
		case now := <-tick.C:
			unpack.checkFolderStats(now)
		case resp := <-unpack.folders.Updates:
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
		case task := <-unpack.taskChan:
			task.result <- task.fn()
		case <-settled:
			return pickups
		case <-timeout.C:
			t.Fatal("timed out waiting for the folder cleanup")
		}

		_, now := unpack.folders.Folders[job]

		switch {
		case now && !tracked:
			pickups++
			settled = nil
		case !now && tracked:
			settled = time.After(settle)
		}

		if tracked = now; pickups > 3 { // a loop never settles.
			return pickups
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

	for _, path := range []string{movie, filepath.Join(job, polledSubs)} {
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

	if got := listFiles(job); !slices.Equal(got, []string{polledSubs, polledArchive}) {
		t.Fatalf("files left %v", got)
	}
}

// Forgetting a failed item leaves it on disk, so the poller still sees it.
func TestForgottenPolledItemStaysForgotten(t *testing.T) {
	t.Parallel()

	cfg := &FolderConfig{DeleteAfter: &cnfg.Duration{}}
	unpack := newPolledUnpackerr(t, cfg)
	job := dropBrokenJob(t, cfg.Path)

	unpack.folders.Snapshot(job)
	unpack.folders.Folders[job] = &Folder{Config: cfg, Status: EXTRACTFAILED}
	unpack.Map[job] = &Extract{App: FolderString, Path: job, Status: EXTRACTFAILED}

	if err := unpack.forgetQueueID(job); err != nil {
		t.Fatal(err)
	}

	unpack.processEvent(&eventData{Config: cfg, Name: "job", File: job, Op: "w CREATE"}, time.Now())

	if _, tracked := unpack.folders.Folders[job]; tracked {
		t.Fatal("a forgotten item was picked up again")
	}
}

// The poller may miss that delete_original removed the item. A second copy with the
// same files and times must still extract.
func TestDeletedOriginalCanBeDroppedAgain(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		moveBack bool
		drop     func(t *testing.T, watch string) string
	}{
		"folder":                 {drop: dropPolledJob},
		"archive file":           {drop: dropPolledArchive},
		"archive file move_back": {drop: dropPolledArchive, moveBack: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := &FolderConfig{
				DeleteOrig: true, MoveBack: test.moveBack, DeleteAfter: &cnfg.Duration{Duration: time.Second},
			}
			unpack := newPolledUnpackerr(t, cfg)
			job := test.drop(t, cfg.Path)
			now := time.Now()

			unpack.folders.Snapshot(job)
			unpack.folders.Finish(job, nil)
			unpack.folders.Folders[job] = &Folder{
				Config: cfg, Status: EXTRACTED, Updated: now.Add(-time.Minute),
				Archives: xtractr.FindCompressedFiles(xtractr.Filter{Path: job}),
			}
			unpack.checkFolderStats(now)

			event := &eventData{Config: cfg, Name: filepath.Base(job), File: job, Op: "w CREATE"}
			unpack.processEvent(event, now)

			if _, tracked := unpack.folders.Folders[job]; tracked {
				t.Fatal("picked up again before it was deleted")
			}

			unpack.deleteRequest(<-unpack.delChan)

			task := <-unpack.taskChan
			task.result <- task.fn()

			if _, err := os.Stat(job); !os.IsNotExist(err) {
				t.Fatalf("original was not deleted: %v", err)
			}

			if unpack.folders.Finished(job) {
				t.Fatal("the record outlived the deleted item")
			}
		})
	}
}

// A copy with the same time can replace a deleted item before the next poll. The
// poller must not take it for the old one.
func TestCopyDroppedBeforeNextPoll(t *testing.T) {
	t.Parallel()

	cfg := &FolderConfig{}
	cfg.Interval.Duration = 2 * polledDelay
	unpack := newPolledUnpackerr(t, cfg)
	archive := dropPolledArchive(t, cfg.Path)

	info, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}

	<-unpack.folders.Events     // the poller found it,
	time.Sleep(polledDelay / 4) // and has stored it.
	unpack.folders.Snapshot(archive)
	unpack.folders.Done(archive)

	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}

	unpack.folders.Deleted(archive)
	dropPolledArchive(t, cfg.Path)

	if err := os.Chtimes(archive, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	for timeout := time.After(10 * polledDelay); ; {
		select {
		case event := <-unpack.folders.Events:
			unpack.processEvent(event, time.Now())

			if _, tracked := unpack.folders.Folders[archive]; tracked {
				return
			}
		case <-timeout:
			t.Fatal("the new copy was not picked up")
		}
	}
}

// Without move_back there is no file list to restore. The item is still done.
func TestRestoredItemStaysDone(t *testing.T) {
	t.Parallel()

	cfg := &FolderConfig{DeleteAfter: &cnfg.Duration{}}
	unpack := newPolledUnpackerr(t, cfg)
	job := dropPolledJob(t, cfg.Path)
	now := time.Now()

	unpack.Map[job] = &Extract{App: FolderString, Path: job, Status: EXTRACTED, Updated: now}
	unpack.seedFolderTracker()
	unpack.checkFolderStats(now)
	unpack.processEvent(&eventData{Config: cfg, Name: "job", File: job, Op: "w WRITE"}, now)

	if _, tracked := unpack.folders.Folders[job]; tracked {
		t.Fatal("a restored item was picked up again")
	}
}

// A leftover file blocks part of the extraction. The other files are in place, and
// must not look new when the item is given up.
func TestBlockedExtractionIsPickedUpOnce(t *testing.T) {
	t.Parallel()

	cfg := &FolderConfig{MoveBack: true, DisableLog: true, DeleteAfter: &cnfg.Duration{}}
	unpack := newPolledUnpackerr(t, cfg)
	unpack.RemnantAction = "off"
	job := dropPolledJob(t, cfg.Path)

	if err := os.WriteFile(filepath.Join(job, polledMovie), []byte("half a movie"), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack.Map[job] = &Extract{
		App: FolderString, Path: job, Status: EXTRACTFAILED, Updated: time.Now().Add(-time.Minute),
		PreFiles: preFilesFromKeys([]string{filepath.Join(job, polledArchive)}),
	}
	unpack.seedFolderTracker()

	if pickups := runPolledJob(t, unpack, job, nil); pickups != 1 {
		t.Errorf("picked up %d times, want 1", pickups)
	}

	if got := listFiles(job); !slices.Contains(got, polledSubs) {
		t.Errorf("nothing was extracted next to the leftover: %v", got)
	}
}
