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

func TestSkipExtensionsFromEnvironment(t *testing.T) {
	t.Setenv("UN_SKIP_EXTENSIONS", "exe, .lnk, ps1")
	dir := t.TempDir()
	unpack, item := newRescanItem(t, dir)
	item.Syncthing = false

	if _, err := cnfg.ParseENV(unpack.Config, unpack.EnvPrefix); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(dir, "episode.zip")
	writeZip(t, archive, map[string]string{"Extras/episode.mkv.LNK": "placeholder", "episode.srt": "keep"})

	files, _ := findDownloadArchives(item)
	unpack.queueDownloadExtract("Show.Name", item, files, time.Now())

	done := finishExtract(t, unpack)
	if done.Error != nil || item.NoRetry || item.Status != EXTRACTED {
		t.Fatalf("expected success, got %v, status %v, no retry %v", done.Error, item.Status, item.NoRetry)
	}

	if !containsFileBase(dir, "episode.srt") {
		t.Fatal("missing subtitle")
	}

	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}

	if containsFileBase(dir, "episode.mkv.LNK") {
		t.Fatal("skipped file reached the download")
	}
}

func TestSkipExtensionsEmptyDownloadKeepsOriginal(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	unpack, item := newRescanItem(t, dir)
	item.Syncthing = false
	item.DeleteOrig = true
	unpack.SkipExtensions = StringSlice{"lnk"}
	archive := filepath.Join(dir, "episode.zip")
	writeZip(t, archive, map[string]string{"show.lnk": "placeholder"})

	files, _ := findDownloadArchives(item)
	unpack.queueDownloadExtract("Show.Name", item, files, time.Now())

	done := finishExtract(t, unpack)
	if done.Error != nil || item.Status != EXTRACTED || len(done.NewFiles) != 0 {
		t.Fatalf("unexpected result: status %v, files %v, error %v", item.Status, done.NewFiles, done.Error)
	}

	unpack.lockHistory()
	unpack.finishImported("Show.Name", item, time.Now())
	unpack.unlockHistory()

	select {
	case <-unpack.delChan:
		t.Fatal("empty extraction queued the original for deletion")
	default:
	}

	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}
}

func TestSkipExtensionsGeneralConfig(t *testing.T) {
	t.Parallel()

	cfg := &Config{SkipExtensions: StringSlice{"exe", "ps1"}}
	clone := cloneConfig(cfg)
	next := generalConfigFrom(clone)

	var dst Config
	applyGeneral(&dst, next)

	next.SkipExtensions[0] = "bat"
	if !slices.Equal(dst.SkipExtensions, []string{"exe", "ps1"}) ||
		!slices.Equal(cfg.SkipExtensions, dst.SkipExtensions) {
		t.Fatal("extension lists were lost or shared")
	}
}

func TestSkipExtensionsWatchedFolder(t *testing.T) {
	t.Parallel()

	for _, mixed := range []bool{true, false} {
		dir := t.TempDir()
		name := filepath.Join(dir, "subtitles.zip")
		entries := map[string]string{"run.ExE": "placeholder"}
		want := EXTRACTEDNOTHING

		if mixed {
			entries["subtitle.srt"] = "text"
			want = EXTRACTED
		}

		writeZip(t, name, entries)
		testSkipFolder(t, dir, name, want)

		if containsFileBase(dir, "run.ExE") || containsFileBase(dir, "subtitle.srt") != mixed {
			t.Fatalf("unexpected output for mixed=%v", mixed)
		}

		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
}

func testSkipFolder(t *testing.T, dir, name string, want ExtractStatus) {
	t.Helper()

	cfg := &FolderConfig{Path: dir, MoveBack: true, DeleteOrig: true}
	unpack := newFolderUnpack(t, cfg)
	unpack.SkipExtensions = StringSlice{"exe"}

	unpack.Xtractr = xtractr.NewQueue(&xtractr.Config{Logger: unpack.Logger, Suffix: suffix})
	defer unpack.Stop()

	folder := &Folder{Config: cfg}
	unpack.folders.Folders[name] = folder
	unpack.extractTrackedItem(name, folder, time.Now())

	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case resp := <-unpack.folders.Updates:
			unpack.folderXtractrCallback(resp)

			if resp.Done {
				if resp.Error != nil || folder.NoRetry || folder.Status != want {
					t.Fatalf("expected status %v, got %v, status %v", want, resp.Error, folder.Status)
				}

				return
			}
		case prog := <-unpack.progChan:
			unpack.handleProgress(prog)
		case <-timeout.C:
			t.Fatal("timed out waiting for watched folder")
		}
	}
}

func TestValidateSkipExtensions(t *testing.T) {
	t.Parallel()

	for _, ext := range []string{"*.exe", ".", "exe,cmd", "foo.lnk", "dir/ps1", ""} {
		if validateSkipExtensions([]string{ext}) == nil {
			t.Errorf("invalid extension accepted: %q", ext)
		}
	}

	if err := validateSkipExtensions([]string{".EXE", "lnk", "ps1"}); err != nil {
		t.Fatal(err)
	}
}
