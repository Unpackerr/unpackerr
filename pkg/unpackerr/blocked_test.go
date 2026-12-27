package unpackerr

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golift.io/cnfg"
	"golift.io/xtractr"
)

func TestBlockedExtensionsFromEnvironment(t *testing.T) {
	t.Setenv("UN_BLOCKED_EXTENSIONS", "exe, .lnk, ps1")
	dir := t.TempDir()
	unpack, item := newRescanItem(t, dir)
	item.Syncthing = false

	if _, err := cnfg.ParseENV(unpack.Config, unpack.EnvPrefix); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(dir, "episode.zip")
	writeZip(t, archive, map[string]string{"Extras/episode.mkv.LNK": "placeholder"})

	files, _ := findDownloadArchives(item)
	unpack.queueDownloadExtract("Show.Name", item, files, time.Now())

	done := finishExtract(t, unpack)
	if !errors.Is(done.Error, xtractr.ErrBlockedExtension) || !item.NoRetry || item.Status != EXTRACTFAILED {
		t.Fatalf("expected terminal extension failure, got %v, status %v, no retry %v", done.Error, item.Status, item.NoRetry)
	}

	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}

	if containsFileBase(dir, "episode.mkv.LNK") {
		t.Fatal("blocked file reached the download")
	}
}

func TestBlockedExtensionsGeneralConfig(t *testing.T) {
	t.Parallel()

	cfg := &Config{BlockedExtensions: StringSlice{"exe", "ps1"}}
	clone := cloneConfig(cfg)
	next := generalConfigFrom(clone)

	var dst Config
	applyGeneral(&dst, next)

	next.BlockedExtensions[0] = "bat"
	if !slices.Equal(dst.BlockedExtensions, []string{"exe", "ps1"}) ||
		!slices.Equal(cfg.BlockedExtensions, dst.BlockedExtensions) {
		t.Fatal("extension lists were lost or shared")
	}
}

func TestBlockedExtensionsWatchedFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	name := filepath.Join(dir, "subtitles.zip")
	writeZip(t, name, map[string]string{"readme.txt": "text", "run.ExE": "placeholder"})

	cfg := &FolderConfig{Path: dir, MoveBack: true}
	unpack := newFolderUnpack(t, cfg)
	unpack.BlockedExtensions = StringSlice{"exe"}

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
				if !errors.Is(resp.Error, xtractr.ErrBlockedExtension) || !folder.NoRetry || folder.Status != EXTRACTFAILED {
					t.Fatalf("expected a blocked file, got %v, status %v", resp.Error, folder.Status)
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

func TestValidateBlockedExtensions(t *testing.T) {
	t.Parallel()

	for _, ext := range []string{"*.exe", ".", "exe,cmd", "foo.lnk", "dir/ps1", ""} {
		if validateBlockedExtensions([]string{ext}) == nil {
			t.Errorf("invalid extension accepted: %q", ext)
		}
	}

	if err := validateBlockedExtensions([]string{".EXE", "lnk", "ps1"}); err != nil {
		t.Fatal(err)
	}
}
