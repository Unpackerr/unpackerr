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

// Moving files back and deleting them both change the folder, and the poller
// reports each change. Cleanup must still run, and nothing may extract twice.
func TestPolledMoveBackCleansUpOnce(t *testing.T) {
	t.Parallel()

	const (
		archive = "movie.zip"
		movie   = "movie.mkv"
		logFile = suffix + ".job.txt"
		soon    = 200 * time.Millisecond
	)

	for name, test := range map[string]struct {
		cfg  FolderConfig
		want []string
	}{
		"delete both": {
			cfg: FolderConfig{DeleteFiles: true, DeleteOrig: true, DeleteAfter: &cnfg.Duration{Duration: soon}},
		},
		"delete files": {
			cfg:  FolderConfig{DeleteFiles: true, DeleteAfter: &cnfg.Duration{Duration: soon}},
			want: []string{archive},
		},
		"delete files without log": {
			cfg:  FolderConfig{DeleteFiles: true, DisableLog: true, DeleteAfter: &cnfg.Duration{Duration: soon}},
			want: []string{archive},
		},
		"delete original": {
			cfg:  FolderConfig{DeleteOrig: true, DeleteAfter: &cnfg.Duration{Duration: soon}},
			want: []string{logFile, movie},
		},
		"delete nothing without log": {
			cfg:  FolderConfig{DisableLog: true, DeleteAfter: &cnfg.Duration{}},
			want: []string{movie, archive},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := test.cfg
			cfg.MoveBack = true
			cfg.Path = t.TempDir()
			cfg.Interval.Duration = 20 * time.Millisecond

			unpack := newPolledUnpackerr(t, &cfg)
			job := dropPolledJob(t, cfg.Path, archive, movie)

			if starts := runPolledJob(t, unpack, job); starts != 1 {
				t.Errorf("extracted %d times, want 1", starts)
			}

			got := listFiles(job)
			slices.Sort(got)

			if !slices.Equal(got, test.want) {
				t.Errorf("files left %v, want %v", got, test.want)
			}
		})
	}
}

func newPolledUnpackerr(t *testing.T, cfg *FolderConfig) *Unpackerr {
	t.Helper()

	unpack := New()
	unpack.StartDelay.Duration = 200 * time.Millisecond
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
func dropPolledJob(t *testing.T, watch, archive, movie string) string {
	t.Helper()

	data, err := buildZip(map[string][]byte{movie: []byte("movie")})
	if err != nil {
		t.Fatal(err)
	}

	staged := filepath.Join(t.TempDir(), "job")
	if err := os.Mkdir(staged, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(staged, archive), data, 0o600); err != nil {
		t.Fatal(err)
	}

	job := filepath.Join(watch, "job")
	if err := os.Rename(staged, job); err != nil {
		t.Fatal(err)
	}

	return job
}

// runPolledJob is the main loop for one watched folder. It returns how many
// extractions started, after giving a repeat enough time to show up.
func runPolledJob(t *testing.T, unpack *Unpackerr, job string) int {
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
