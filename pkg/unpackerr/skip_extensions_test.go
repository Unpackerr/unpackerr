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
		testSkipFolder(t, dir, name, true, want)

		if containsFileBase(dir, "run.ExE") || containsFileBase(dir, "subtitle.srt") != mixed {
			t.Fatalf("unexpected output for mixed=%v", mixed)
		}

		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
}

func testSkipFolder(t *testing.T, dir, name string, moveBack bool, want ExtractStatus) (*Unpackerr, *Folder) {
	t.Helper()

	cfg := &FolderConfig{Path: dir, MoveBack: moveBack, DeleteOrig: true}
	cfg.DeleteAfter = &cnfg.Duration{Duration: time.Second}
	unpack := newFolderUnpack(t, cfg)
	unpack.SkipExtensions = StringSlice{"exe"}

	unpack.Xtractr = xtractr.NewQueue(&xtractr.Config{Logger: unpack.Logger, Suffix: suffix})

	t.Cleanup(func() { unpack.Stop() })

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

				return unpack, folder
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

func TestSkipExtensionsDirectoryOnly(t *testing.T) {
	t.Parallel()

	for _, moveBack := range []bool{false, true} {
		root := t.TempDir()
		dir := filepath.Join(root, "download")

		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		tools := filepath.Join(dir, "tools.zip")
		writeZip(t, tools, map[string]string{"Show/": "", "Show/setup.exe": "skip"})
		unpack, folder := testSkipFolder(t, root, dir, moveBack, EXTRACTEDNOTHING)
		unpack.checkFolderStats(folder.Updated.Add(time.Hour))

		select {
		case req := <-unpack.delChan:
			t.Fatalf("directory-only output queued deletion of %v", req.Paths)
		default:
		}

		if _, err := os.Stat(tools); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSkipExtensionsWatchedFolderDelete(t *testing.T) {
	t.Parallel()

	for _, moveBack := range []bool{false, true} {
		for _, restart := range []bool{false, true} {
			root := t.TempDir()
			dir := filepath.Join(root, "download")

			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}

			tools, movie := writeSiblingArchives(t, dir)
			unpack, folder := testSkipFolder(t, root, dir, moveBack, EXTRACTED)

			// The delete timer must protect the same sources after a restart.
			if restart {
				rec := historyFromExtract(dir, unpack.Map[dir])
				restored := &Extract{Status: rec.Status, Updated: rec.Updated}
				applyHistoryRestoreResp(restored, rec, "")

				unpack.folders.Folders[dir] = folderFromExtract(restored, folder.Config)
			}

			unpack.checkFolderStats(folder.Updated.Add(time.Hour))
			checkQueuedDeletion(t, unpack, tools, movie)
		}
	}
}

func TestSkipExtensionsImportedSiblings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	unpack, item := newRescanItem(t, dir)
	item.Syncthing = false
	item.DeleteOrig = true
	unpack.SkipExtensions = StringSlice{"exe"}
	tools, movie := writeSiblingArchives(t, dir)
	files, _ := findDownloadArchives(item)
	unpack.queueDownloadExtract("Show.Name", item, files, time.Now())

	done := finishExtract(t, unpack)
	if done.Error != nil || len(done.Skipped) != 1 || done.Skipped[0].Archive != tools {
		t.Fatalf("unexpected skips %v, error %v", done.Skipped, done.Error)
	}

	unpack.lockHistory()
	unpack.finishImported("Show.Name", item, time.Now())
	unpack.unlockHistory()
	checkQueuedDeletion(t, unpack, tools, movie)
}

func writeSiblingArchives(t *testing.T, dir string) (string, string) {
	t.Helper()

	tools, movie := filepath.Join(dir, "tools.zip"), filepath.Join(dir, "movie.zip")
	writeZip(t, tools, map[string]string{"setup.exe": "skip"})
	writeZip(t, movie, map[string]string{"movie.mkv": "keep"})

	return tools, movie
}

func checkQueuedDeletion(t *testing.T, unpack *Unpackerr, keep, remove string) {
	t.Helper()

	select {
	case req := <-unpack.delChan:
		unpack.deleteRequest(req)
	default:
		t.Fatal("no deletion queued")
	}

	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("skipped archive lost: %v", err)
	}

	if _, err := os.Stat(remove); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed, got %v", remove, err)
	}
}

func TestSkipExtensionsNestedWithPayload(t *testing.T) {
	t.Parallel()

	for _, moveBack := range []bool{false, true} {
		root := t.TempDir()
		dir := filepath.Join(root, "download")

		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		inner, err := buildZip(map[string][]byte{"setup.exe": []byte("skip")})
		if err != nil {
			t.Fatal(err)
		}

		outer := filepath.Join(dir, "outer.zip")
		writeZip(t, outer, map[string]string{"inner.zip": string(inner), "movie.mkv": "keep"})

		unpack, folder := testSkipFolder(t, root, dir, moveBack, EXTRACTED)

		output := dir
		if !moveBack {
			output += suffix
		}

		movie := filepath.Join(output, "movie.mkv")
		if _, err := os.Stat(movie); err != nil {
			t.Fatal(err)
		}

		folder.Config.DeleteFiles = true
		unpack.checkFolderStats(folder.Updated.Add(time.Hour))
		checkQueuedDeletion(t, unpack, outer, movie)

		select {
		case req := <-unpack.delChan:
			t.Fatalf("unexpected second deletion of %v", req.Paths)
		default:
		}
	}
}

func TestSkipExtensionsRescan(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	unpack, item := newRescanItem(t, dir)
	unpack.SkipExtensions = StringSlice{"exe"}
	item.DeleteOrig = true
	tools, movie := filepath.Join(dir, "tools.zip"), filepath.Join(dir, "movie.zip")
	writeZip(t, tools, map[string]string{"setup.exe": "skip"})
	rescanPass(t, unpack, item, time.Now())

	// The second pass has no skipped members of its own.
	writeZip(t, movie, map[string]string{"movie.mkv": "movie"})
	rescanPass(t, unpack, item, time.Now())

	if len(item.Resp.Skipped) != 1 || item.Resp.Skipped[0].Archive != tools {
		t.Fatalf("lost first pass skips: %v", item.Resp.Skipped)
	}

	unpack.lockHistory()
	unpack.finishImported("Show.Name", item, time.Now())
	unpack.unlockHistory()
	checkQueuedDeletion(t, unpack, tools, movie)
}
