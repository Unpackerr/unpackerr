package unpackerr

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golift.io/starr"
	"golift.io/starr/sonarr"
	"golift.io/xtractr"
)

func restoreTestUnpackerr(t *testing.T) *Unpackerr {
	t.Helper()

	unpack := New()
	unpack.KeepHistory = 20
	unpack.histPath = filepath.Join(t.TempDir(), historyFileName)
	unpack.RetryDelay.Duration = time.Minute
	unpack.Sonarr = instanceMap([]*SonarrConfig{{}})
	unpack.Sonarr["0"].Name = "Sportarr"
	unpack.Sonarr["0"].URL = "http://sonarr:8989"

	return unpack
}

func TestRestoreQueueExtractedAndImported(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), App: "Sportarr", URL: "http://sonarr:8989",
		Path: "/dl/show", Status: EXTRACTED, Updated: now.Add(-time.Hour),
		NewFiles: []string{"/dl/show/ep.mkv"}, DeleteDelay: "5m", Elapsed: "3s",
		OrigFiles: []string{"/dl/show/show.rar"}, ExtraFiles: []string{"/dl/show/nested.rar"},
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "movie", Kind: string(starr.Radarr), App: "Radarr", URL: "http://radarr:7878",
		Path: "/dl/movie", Status: IMPORTED, Updated: now.Add(-time.Minute),
		NewFiles: []string{"/dl/movie/film.mkv"}, DeleteOrig: true, DeleteDelay: "2m",
	})
	unpack.restoreQueueFromHistory()

	show := unpack.Map["show"]
	if show == nil || show.Status != EXTRACTED || show.App != starr.Sonarr || show.Name != "Sportarr" {
		t.Fatalf("extracted %+v", show)
	}

	if show.Resp == nil || len(show.Resp.NewFiles) != 1 || show.DeleteDelay != 5*time.Minute ||
		show.Resp.Elapsed != 3*time.Second || show.Resp.Archives.Count() != 1 || show.Resp.Extras.Count() != 1 {
		t.Fatalf("extracted files/delay %+v", show)
	}

	movie := unpack.Map["movie"]
	if movie == nil || movie.Status != IMPORTED || !movie.DeleteOrig || movie.App != starr.Radarr {
		t.Fatalf("imported %+v", movie)
	}
}

func TestRestoreQueueInterruptedAndQueued(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	unpack.upsertHistory(HistoryRecord{
		ID: "mid", Kind: string(starr.Sonarr), App: "Sportarr", URL: "http://sonarr:8989",
		Path: "/dl/mid", Status: EXTRACTING, Updated: now, PreFiles: []string{"/dl/mid/keep.txt"},
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "queued", Kind: string(starr.Lidarr), App: "Lidarr", Path: "/dl/album",
		Status: QUEUED, Updated: now,
	})
	unpack.restoreQueueFromHistory()

	mid := unpack.Map["mid"]
	if mid == nil || mid.Status != EXTRACTFAILED {
		t.Fatalf("extracting %+v", mid)
	}

	if _, ok := mid.PreFiles["/dl/mid/keep.txt"]; !ok {
		t.Fatalf("preFiles %+v", mid.PreFiles)
	}

	if mid.Resp == nil || !errors.Is(mid.Resp.Error, errInterruptedRestart) {
		t.Fatalf("interrupted %v", mid.Resp)
	}

	queued := unpack.Map["queued"]
	if queued == nil || queued.Status != WAITING || queued.App != starr.Lidarr {
		t.Fatalf("queued %+v", queued)
	}
}

func TestRestoreQueueSkipsOldAndDeleted(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	unpack.upsertHistory(HistoryRecord{
		ID: "old", Kind: string(starr.Sonarr), Path: "/dl/old", Status: IMPORTED,
		Updated: now.Add(-80 * time.Hour),
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "gone", Kind: string(starr.Sonarr), Path: "/dl/gone", Status: DELETED, Updated: now,
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map["old"] != nil || unpack.Map["gone"] != nil {
		t.Fatalf("skipped rows present: %+v", unpack.Map)
	}
}

func TestHistorySnapshotHidesInFlight(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), Path: "/dl/show",
		Status: EXTRACTED, Updated: now,
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "mid", Kind: string(starr.Sonarr), Path: "/dl/mid",
		Status: EXTRACTING, Updated: now,
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "queued", Kind: string(starr.Lidarr), Path: "/dl/album",
		Status: QUEUED, Updated: now,
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "done", Kind: string(starr.Radarr), Path: "/dl/movie",
		Status: IMPORTED, Updated: now,
	})

	for _, rec := range unpack.historySnapshot() {
		if rec.Status == EXTRACTED || rec.Status == EXTRACTING || rec.Status == QUEUED {
			t.Fatalf("history API leaked in-flight %+v", rec)
		}
	}

	if len(unpack.historySnapshot()) != 1 {
		t.Fatalf("want imported only, got %+v", unpack.historySnapshot())
	}
}

func TestRestoreQueueMatchesURLWhenKindMissing(t *testing.T) {
	t.Parallel()

	unpack := New()
	unpack.KeepHistory = 10
	unpack.histPath = filepath.Join(t.TempDir(), historyFileName)
	unpack.Sonarr = instanceMap([]*SonarrConfig{{}})
	unpack.Sonarr["0"].URL = "http://sonarr:8989"

	unpack.upsertHistory(HistoryRecord{
		ID: "legacy", App: "Sportarr", URL: "http://sonarr:8989", Path: "/dl/legacy",
		Status: EXTRACTED, Updated: time.Now(),
	})

	unpack.restoreQueueFromHistory()

	got := unpack.Map["legacy"]
	if got == nil || got.App != starr.Sonarr || got.Name != "Sportarr" {
		t.Fatalf("%+v", got)
	}
}

func TestRestoreQueueSkipsExistingMapEntry(t *testing.T) {
	t.Parallel()

	unpack := New()
	unpack.KeepHistory = 10
	unpack.histPath = filepath.Join(t.TempDir(), historyFileName)
	unpack.Map["show"] = &Extract{Path: "/live", Status: WAITING, App: starr.Sonarr}

	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), Path: "/dl/show",
		Status: EXTRACTED, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map["show"].Path != "/live" || unpack.Map["show"].Status != WAITING {
		t.Fatalf("clobbered %+v", unpack.Map["show"])
	}
}

func TestMaybeRecordHistoryWritesExtracted(t *testing.T) {
	t.Parallel()

	unpack := New()
	unpack.KeepHistory = 10
	unpack.histPath = filepath.Join(t.TempDir(), historyFileName)

	unpack.maybeRecordHistory("show", &Extract{
		App:     starr.Sonarr,
		Name:    "Sportarr",
		Path:    "/dl/show",
		Status:  EXTRACTED,
		Updated: time.Now(),
		Resp:    &xtractr.Response{NewFiles: []string{"/dl/show/ep.mkv"}},
	})

	if len(unpack.records) != 1 || unpack.records[0].Kind != string(starr.Sonarr) ||
		len(unpack.records[0].NewFiles) != 1 {
		t.Fatalf("%+v", unpack.records)
	}

	if len(unpack.historySnapshot()) != 0 {
		t.Fatal("extracted should not appear on GET /api/history")
	}
}

func TestClearHistoryKeepsExtracted(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), App: "Sportarr", URL: "http://sonarr:8989",
		Path: "/dl/show", Status: EXTRACTED, Updated: now, NewFiles: []string{"/dl/show/ep.mkv"},
	})
	unpack.upsertHistory(HistoryRecord{
		ID: "movie", Kind: string(starr.Radarr), Path: "/dl/movie", Status: IMPORTED, Updated: now,
	})

	if err := unpack.clearHistory(); err != nil {
		t.Fatal(err)
	}

	if len(unpack.historySnapshot()) != 0 {
		t.Fatalf("finished rows after clear %+v", unpack.historySnapshot())
	}

	if len(unpack.records) != 1 || unpack.records[0].ID != "show" {
		t.Fatalf("resume row %+v", unpack.records)
	}

	unpack.restoreQueueFromHistory()

	show := unpack.Map["show"]
	if show == nil || show.Status != EXTRACTED {
		t.Fatalf("extracted after clear %+v", show)
	}

	if unpack.Map["movie"] != nil {
		t.Fatal("cleared imported row restored")
	}
}

func TestRestoreQueueSkipsForgotten(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	unpack.upsertHistory(HistoryRecord{
		ID: "kept", Kind: string(starr.Sonarr), Path: "/dl/kept",
		Status: IMPORTED, Updated: time.Now(), Forgotten: true,
		NewFiles: []string{"/dl/kept/ep.mkv"}, DeleteDelay: "1s",
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map["kept"] != nil {
		t.Fatal("forgotten item restored into map")
	}

	if !unpack.isForgotten("kept") {
		t.Fatal("forgotten tombstone not rehydrated")
	}
}

func TestForgetPersistsAndSkipsRestore(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()
	item := &Extract{
		App: starr.Sonarr, Path: "/dl/show", Status: IMPORTED, Updated: now,
		Resp:        &xtractr.Response{NewFiles: []string{"/dl/show/ep.mkv"}},
		DeleteDelay: time.Minute,
	}
	unpack.Map["show"] = item
	unpack.maybeRecordHistory("show", item)

	if err := unpack.forgetQueueID("show"); err != nil {
		t.Fatal(err)
	}

	if unpack.Map["show"] != nil {
		t.Fatal("still in map")
	}

	if len(unpack.records) != 1 || !unpack.records[0].Forgotten {
		t.Fatalf("history forgotten flag %+v", unpack.records)
	}

	unpack.Map = make(map[string]*Extract)
	unpack.forgotten = make(map[string]struct{})
	unpack.restoreQueueFromHistory()

	if unpack.Map["show"] != nil {
		t.Fatal("forgotten imported item resurrected")
	}

	if !unpack.isForgotten("show") {
		t.Fatal("tombstone missing after restore")
	}
}

func TestRestoreQueueFolderExtracted(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	cfg := &FolderConfig{Path: watch}
	unpack.folders.Config = []*FolderConfig{cfg}
	name := filepath.Join(watch, "movie")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: EXTRACTED, Updated: time.Now().Add(-time.Minute), Retries: 1,
		NewFiles:  []string{filepath.Join(name, "ep.mkv")},
		OrigFiles: []string{filepath.Join(name, "movie.rar")},
		PreFiles:  []string{filepath.Join(name, "keep.txt")},
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map[name]
	if item == nil || item.Status != EXTRACTED || item.App != FolderString || item.Retries != 1 {
		t.Fatalf("map %+v", item)
	}

	folder := unpack.folders.Folders[name]
	if folder == nil || folder.Status != EXTRACTED || folder.Retries != 1 || folder.Config != cfg {
		t.Fatalf("tracker %+v", folder)
	}

	if len(folder.Files) != 1 || len(folder.Archives.List()) != 1 {
		t.Fatalf("files %+v archives %+v", folder.Files, folder.Archives)
	}

	if _, ok := folder.PreFiles[filepath.Join(name, "keep.txt")]; !ok {
		t.Fatalf("preFiles %+v", folder.PreFiles)
	}
}

func TestRestoreQueueFolderInterruptedRetries(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	cfg := &FolderConfig{Path: watch}
	unpack.folders.Config = []*FolderConfig{cfg}
	name := filepath.Join(watch, "bad.zip")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: EXTRACTING, Updated: time.Now(), Retries: 1,
		PreFiles: []string{filepath.Join(name, "keep.txt")},
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map[name]
	if item == nil || item.Status != EXTRACTFAILED || item.Retries != 1 {
		t.Fatalf("map %+v", item)
	}

	folder := unpack.folders.Folders[name]
	if folder == nil || folder.Status != EXTRACTFAILED || folder.Retries != 1 {
		t.Fatalf("tracker %+v", folder)
	}

	if _, ok := folder.PreFiles[filepath.Join(name, "keep.txt")]; !ok {
		t.Fatalf("preFiles %+v", folder.PreFiles)
	}

	unpack.checkFolderStats(time.Now())

	if folder = unpack.folders.Folders[name]; folder == nil || folder.Status != WAITING || folder.Retries != 2 {
		t.Fatalf("retry %+v", folder)
	}

	if item = unpack.Map[name]; item == nil || item.Status != WAITING || item.Retries != 2 {
		t.Fatalf("retry map %+v", item)
	}
}

func TestRestoreQueueFolderWatchPathGone(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	unpack.folders.Config = []*FolderConfig{{Path: t.TempDir()}}
	unpack.upsertHistory(HistoryRecord{
		ID: "/other/movie", Kind: FolderString, App: FolderString, Path: "/other/movie",
		Status: EXTRACTED, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map["/other/movie"] != nil {
		t.Fatal("restored folder for a path that is not watched")
	}

	if unpack.folders.Folders["/other/movie"] != nil {
		t.Fatal("tracker has unmatched folder")
	}
}

func TestSeedFolderTrackerDropsUnwatched(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	name := filepath.Join(t.TempDir(), "movie")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: EXTRACTED, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map[name] == nil {
		t.Fatal("folder should stay in map until the watcher exists")
	}

	unpack.seedFolderTracker()

	if unpack.Map[name] != nil || unpack.folders.Folders[name] != nil {
		t.Fatal("unwatched restored folder should drop after PollFolders")
	}
}

func TestRestoreQueueFolderImportedSkipped(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	unpack.folders.Config = []*FolderConfig{{Path: watch}}
	name := filepath.Join(watch, "movie")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: IMPORTED, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map[name] != nil {
		t.Fatal("folder imported row restored")
	}
}

func TestRestoreQueueForgottenFolderNotRestored(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	name := filepath.Join(watch, "movie")
	unpack.folders.Config = []*FolderConfig{{Path: watch}}
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: EXTRACTED, Updated: time.Now(), Forgotten: true,
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map[name] != nil {
		t.Fatal("forgotten folder restored")
	}

	if unpack.isForgotten(name) {
		t.Fatal("folder forget should not rehydrate a Starr tombstone")
	}
}

func TestRestoreQueueFolderWaiting(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	unpack.folders.Config = []*FolderConfig{{Path: watch}}
	name := filepath.Join(watch, "movie")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: WAITING, Updated: time.Now(), Retries: 0, NoRetry: false,
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map[name]
	folder := unpack.folders.Folders[name]

	if item == nil || item.Status != WAITING || item.Retries != 0 || item.NoRetry {
		t.Fatalf("waiting folder %+v", item)
	}

	if folder == nil || folder.Status != WAITING || folder.Retries != 0 || folder.NoRetry {
		t.Fatalf("waiting tracker %+v", folder)
	}
}

func TestRestoreQueueStarrWaitingSkipped(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), App: "Sportarr", URL: "http://sonarr:8989",
		Path: "/dl/show", Status: WAITING, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	if unpack.Map["show"] != nil {
		t.Fatal("starr waiting row restored")
	}
}

func TestRestoreQueueFolderQueuedBecomesWaiting(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	watch := t.TempDir()
	unpack.folders.Config = []*FolderConfig{{Path: watch}}
	name := filepath.Join(watch, "movie.rar")
	unpack.upsertHistory(HistoryRecord{
		ID: name, Kind: FolderString, App: FolderString, Path: name,
		Status: QUEUED, Updated: time.Now(),
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map[name]
	folder := unpack.folders.Folders[name]

	if item == nil || item.Status != WAITING || folder == nil || folder.Status != WAITING {
		t.Fatalf("queued folder %+v tracker %+v", item, folder)
	}
}

func TestMaybeRecordHistoryWritesOrigFiles(t *testing.T) {
	t.Parallel()

	unpack := New()
	unpack.KeepHistory = 10
	unpack.histPath = filepath.Join(t.TempDir(), historyFileName)

	unpack.maybeRecordHistory("/watch/a", &Extract{
		App:     FolderString,
		Path:    "/watch/a",
		Status:  EXTRACTED,
		Updated: time.Now(),
		Resp: &xtractr.Response{
			NewFiles: []string{"/watch/a/ep.mkv"},
			Archives: xtractr.ArchiveList{"/watch/a": []string{"/watch/a/a.rar"}},
			Extras:   xtractr.ArchiveList{"/watch/a": []string{"/watch/a/nested.rar"}},
		},
	})

	if len(unpack.records) != 1 || len(unpack.records[0].OrigFiles) != 1 ||
		unpack.records[0].OrigFiles[0] != "/watch/a/a.rar" ||
		len(unpack.records[0].ExtraFiles) != 1 || unpack.records[0].ExtraFiles[0] != "/watch/a/nested.rar" {
		t.Fatalf("%+v", unpack.records)
	}
}

func disabledDeleteFixture(t *testing.T) (*Unpackerr, string) {
	t.Helper()

	const (
		url   = "http://sonarr:8989"
		title = "show"
	)

	unpack := restoreTestUnpackerr(t)
	unpack.Sonarr["0"].Queue = &sonarr.Queue{Records: []*sonarr.QueueRecord{{Title: title}}}
	unpack.Sonarr["0"].polled = true
	unpack.upsertHistory(HistoryRecord{
		ID: title, Kind: string(starr.Sonarr), App: "Sportarr", URL: url,
		Path: "/dl/show", Status: EXTRACTED, Updated: time.Now().Add(-time.Hour),
		DeleteOrig: true, DeleteDelay: "-1s",
		NewFiles: []string{"/dl/show/ep.mkv"},
		Unpacked: []string{"/dl/show/show.rar"},
	})
	unpack.restoreQueueFromHistory()

	return unpack, title
}

func TestDisabledDeleteLeavesHistory(t *testing.T) {
	t.Parallel()

	unpack, title := disabledDeleteFixture(t)
	item := unpack.Map[title]

	if item == nil || item.Status != EXTRACTED || item.DeleteDelay != -time.Second || item.DeleteOrig {
		t.Fatalf("restored while the queue still lists it: %+v", item)
	}

	unpack.checkQueueChanges(time.Now())

	if item := unpack.Map[title]; item == nil || item.Status != EXTRACTED || item.DeleteDelay != -time.Second {
		t.Fatalf("still listed: %+v", item)
	}

	unpack.Sonarr["0"].Queue = &sonarr.Queue{}
	unpack.checkQueueChanges(time.Now())

	if unpack.Map[title] != nil {
		t.Fatalf("still in the live queue: %+v", unpack.Map[title])
	}

	var kept HistoryRecord

	for _, rec := range unpack.records {
		if rec.ID == title {
			kept = rec
		}
	}

	if kept.Status != DELETED || kept.DeleteOrig || kept.DeleteDelay != "-1s" ||
		len(kept.NewFiles) != 1 || len(kept.Unpacked) != 1 {
		t.Fatalf("history %+v", kept)
	}

	select {
	case req := <-unpack.delChan:
		t.Fatalf("queued a delete: %+v", req)
	default:
	}

	unpack.restoreQueueFromHistory()

	if unpack.Map[title] != nil {
		t.Fatalf("restart restored a deleted row: %+v", unpack.Map[title])
	}
}

func TestRestoreFollowsDisabledInstance(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	unpack.Sonarr["0"].DeleteDelay.Duration = -time.Second
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), URL: "http://sonarr:8989",
		Path: "/dl/show", Status: EXTRACTED, Updated: time.Now(),
		DeleteOrig: true, DeleteDelay: "30m",
		NewFiles: []string{"/dl/show/ep.mkv"},
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map["show"]
	if item == nil || item.DeleteDelay != -time.Second || item.DeleteOrig {
		t.Fatalf("instance -1s: %+v", item)
	}
}

func TestRestoreKeepsSavedDisabledDelay(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	unpack.Sonarr["0"].DeleteDelay.Duration = 30 * time.Minute
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), URL: "http://sonarr:8989",
		Path: "/dl/show", Status: EXTRACTED, Updated: time.Now(),
		DeleteOrig: true, DeleteDelay: "-1s",
		NewFiles: []string{"/dl/show/ep.mkv"},
	})
	unpack.restoreQueueFromHistory()

	item := unpack.Map["show"]
	if item == nil || item.DeleteDelay != -time.Second || item.DeleteOrig {
		t.Fatalf("saved -1s: %+v", item)
	}
}

func TestLiveItemFollowsDisabledInstance(t *testing.T) {
	t.Parallel()

	const url = "http://sonarr:8989"

	unpack := New()
	unpack.Sonarr = instanceMap([]*SonarrConfig{{
		URL: url, Protocols: defaultProtocol,
		Queue: &sonarr.Queue{Records: []*sonarr.QueueRecord{{Title: "listed"}}},
	}})
	unpack.Sonarr["0"].polled = true
	unpack.Sonarr["0"].DeleteDelay.Duration = -time.Second
	unpack.Sonarr["0"].DeleteOrig = true

	for _, name := range []string{"gone", "listed"} {
		item := &Extract{
			App: starr.Sonarr, URL: url, Path: "/dl/" + name, Status: IMPORTED,
			DeleteOrig: true, DeleteDelay: 30 * time.Minute,
			Updated: time.Now().Add(-time.Hour),
			Resp:    &xtractr.Response{NewFiles: []string{"/dl/" + name + "/a.mkv"}},
		}
		item.XProg = &ExtractProgress{Extract: item}
		unpack.Map[name] = item
	}

	unpack.checkQueueChanges(time.Now())

	listed := unpack.Map["listed"]
	if listed == nil || listed.Status != EXTRACTED || listed.DeleteDelay != -time.Second || listed.DeleteOrig {
		t.Fatalf("still listed: %+v", listed)
	}

	gone := unpack.Map["gone"]
	if gone == nil || gone.Status != IMPORTED || gone.DeleteDelay != -time.Second || gone.DeleteOrig {
		t.Fatalf("saved delay still armed: %+v", gone)
	}

	unpack.checkExtractDone(time.Now())

	if unpack.Map["gone"] != nil || unpack.Map["listed"] == nil || unpack.Map["listed"].DeleteDelay != -time.Second {
		t.Fatalf("after cleanup %+v", unpack.Map)
	}

	select {
	case req := <-unpack.delChan:
		t.Fatalf("queued a delete: %+v", req)
	default:
	}

	var kept HistoryRecord

	for _, rec := range unpack.records {
		if rec.ID == "gone" {
			kept = rec
		}
	}

	if kept.Status != DELETED || kept.DeleteOrig || kept.DeleteDelay != "-1s" || len(kept.NewFiles) != 1 {
		t.Fatalf("history %+v", kept)
	}
}

func TestDisabledDelayIsSavedOnTheHistoryRow(t *testing.T) {
	t.Parallel()

	const url = "http://sonarr:8989"

	unpack := restoreTestUnpackerr(t)
	unpack.Sonarr["0"].polled = true
	unpack.Sonarr["0"].Queue = &sonarr.Queue{Records: []*sonarr.QueueRecord{{Title: "show"}}}
	unpack.Sonarr["0"].DeleteDelay.Duration = -time.Second
	updated := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), URL: url,
		Path: "/dl/show", Status: EXTRACTED, Updated: updated,
		DeleteOrig: true, DeleteDelay: "30m",
		NewFiles: []string{"/dl/show/ep.mkv"},
	})

	item := &Extract{
		App: starr.Sonarr, URL: url, Path: "/dl/show", Status: EXTRACTED,
		DeleteOrig: true, DeleteDelay: 30 * time.Minute, Updated: updated,
		Resp: &xtractr.Response{NewFiles: []string{"/dl/show/ep.mkv"}},
	}
	item.XProg = &ExtractProgress{Extract: item}
	unpack.Map["show"] = item
	unpack.checkQueueChanges(time.Now())

	if item.Status != EXTRACTED || item.DeleteDelay != -time.Second || item.DeleteOrig || !item.Updated.Equal(updated) {
		t.Fatalf("live %+v", item)
	}

	var saved HistoryRecord

	for _, rec := range unpack.records {
		if rec.ID == "show" {
			saved = rec
		}
	}

	if saved.Status != EXTRACTED || saved.DeleteOrig || saved.DeleteDelay != "-1s" || !saved.Updated.Equal(updated) {
		t.Fatalf("history %+v", saved)
	}

	unpack.Sonarr["0"].DeleteDelay.Duration = 30 * time.Minute
	delete(unpack.Map, "show")
	unpack.restoreQueueFromHistory()

	if got := unpack.Map["show"]; got == nil || got.DeleteDelay != -time.Second || got.DeleteOrig {
		t.Fatalf("restored after deletes were turned back on: %+v", got)
	}
}

func TestWaitingRetryKeepsDisabledDelay(t *testing.T) {
	t.Parallel()

	const url = "http://sonarr:8989"

	unpack := restoreTestUnpackerr(t)
	unpack.Sonarr["0"].polled = true
	unpack.Sonarr["0"].Queue = &sonarr.Queue{Records: []*sonarr.QueueRecord{{Title: "show"}}}
	unpack.Sonarr["0"].DeleteDelay.Duration = -time.Second
	updated := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	unpack.upsertHistory(HistoryRecord{
		ID: "show", Kind: string(starr.Sonarr), URL: url,
		Path: "/dl/show", Status: EXTRACTFAILED, Updated: updated,
		DeleteOrig: true, DeleteDelay: "30m",
	})

	item := &Extract{
		App: starr.Sonarr, URL: url, Path: "/dl/show", Status: WAITING,
		DeleteOrig: true, DeleteDelay: 30 * time.Minute, Updated: updated,
	}
	item.XProg = &ExtractProgress{Extract: item}
	unpack.Map["show"] = item
	unpack.Map["fresh"] = &Extract{
		App: starr.Sonarr, URL: url, Path: "/dl/fresh", Status: WAITING,
		DeleteDelay: 30 * time.Minute, Updated: updated,
		XProg: &ExtractProgress{},
	}
	unpack.checkQueueChanges(time.Now())

	if item.Status != WAITING || item.DeleteDelay != -time.Second || item.DeleteOrig {
		t.Fatalf("live %+v", item)
	}

	var saved HistoryRecord

	for _, rec := range unpack.records {
		if rec.ID == "fresh" {
			t.Fatalf("created a waiting row: %+v", rec)
		}

		if rec.ID == "show" {
			saved = rec
		}
	}

	if saved.Status != EXTRACTFAILED || saved.DeleteOrig || saved.DeleteDelay != "-1s" ||
		!saved.Updated.Equal(updated) {
		t.Fatalf("history %+v", saved)
	}

	unpack.Sonarr["0"].DeleteDelay.Duration = 30 * time.Minute
	delete(unpack.Map, "show")
	unpack.restoreQueueFromHistory()

	got := unpack.Map["show"]
	if got == nil || got.Status != EXTRACTFAILED || got.DeleteDelay != -time.Second || got.DeleteOrig {
		t.Fatalf("restored %+v", got)
	}
}

func TestStaleSweepSkipsDisabledDelete(t *testing.T) {
	t.Parallel()

	const url = "http://sonarr:8989"

	unpack := New()
	unpack.Sonarr = instanceMap([]*SonarrConfig{{
		URL: url, Protocols: defaultProtocol,
		Queue: &sonarr.Queue{Records: []*sonarr.QueueRecord{{Title: "kept"}, {Title: "running"}}},
	}})
	unpack.Sonarr["0"].polled = true
	old := time.Now().Add(-staleItemTimeout - time.Hour)

	for name, status := range map[string]ExtractStatus{"kept": EXTRACTED, "running": QUEUED, "stale": EXTRACTED} {
		delay := 5 * time.Minute
		if name != "stale" {
			delay = -time.Second
		}

		item := &Extract{
			App: starr.Sonarr, URL: url, Path: "/dl/" + name, Status: status,
			DeleteDelay: delay, Updated: old,
		}
		item.XProg = &ExtractProgress{Extract: item}
		unpack.Map[name] = item
	}

	unpack.checkExtractDone(time.Now())

	if unpack.Map["kept"].Status != EXTRACTED || unpack.Map["running"].Status != QUEUED ||
		unpack.Map["stale"].Status != DELETED {
		t.Fatalf("kept %s running %s stale %s",
			unpack.Map["kept"].Status, unpack.Map["running"].Status, unpack.Map["stale"].Status)
	}
}

func TestDisabledDeleteKeepsInflightExtract(t *testing.T) {
	t.Parallel()

	const url = "http://sonarr:8989"

	unpack := New()
	unpack.Sonarr = instanceMap([]*SonarrConfig{{URL: url, Protocols: defaultProtocol, Queue: &sonarr.Queue{}}})
	unpack.Sonarr["0"].polled = true

	for name, status := range map[string]ExtractStatus{"queued": QUEUED, "running": EXTRACTING} {
		item := &Extract{
			App: starr.Sonarr, URL: url, Path: "/dl/" + name, Status: status,
			DeleteDelay: -time.Second, Updated: time.Now(),
		}
		item.XProg = &ExtractProgress{Extract: item}
		unpack.Map[name] = item
	}

	unpack.checkQueueChanges(time.Now())

	if unpack.Map["queued"] == nil || unpack.Map["queued"].Status != QUEUED ||
		unpack.Map["running"] == nil || unpack.Map["running"].Status != EXTRACTING || unpack.Finished != 0 {
		t.Fatalf("inflight %+v finished %d", unpack.Map, unpack.Finished)
	}

	unpack.Map["running"].Status = EXTRACTED

	client := &liveClient{
		topics: map[string]struct{}{topicQueue: {}},
		info:   authInfo{Permissions: []string{PermReadSystemQueue, PermReadSystemStats}},
		send:   make(chan []byte, 4),
	}
	unpack.hub.clients[client] = struct{}{}
	unpack.checkQueueChanges(time.Now())
	unpack.hub.flushQueue()

	if unpack.Map["running"] != nil || unpack.Map["queued"] == nil || unpack.Finished != 1 {
		t.Fatalf("after callback map %+v finished %d", unpack.Map, unpack.Finished)
	}

	got := decodeQueue(t, <-client.send)
	if got.Stats == nil || got.Stats.Finished != 1 || len(got.Items) != 1 || got.Items[0].ID != "queued" {
		t.Fatalf("queue frame stats %+v items %+v", got.Stats, got.Items)
	}
}

func TestFolderConfigForPathPrefersLongerWatch(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	parent := &FolderConfig{Path: root}
	child := &FolderConfig{Path: filepath.Join(root, "tv")}
	got := folderConfigForPath([]*FolderConfig{parent, child}, filepath.Join(root, "tv", "show"))

	if got != child {
		t.Fatalf("got %+v", got)
	}
}

func TestFolderConfigForPathRootWatch(t *testing.T) {
	t.Parallel()

	rootPath := filepath.Clean("/")
	root := &FolderConfig{Path: rootPath}
	nestedPath := filepath.Join(rootPath, "downloads")
	nested := &FolderConfig{Path: nestedPath}
	item := filepath.Join(nestedPath, "movie")

	if got := folderConfigForPath([]*FolderConfig{root}, item); got != root {
		t.Fatalf("root watch %q missed %q", rootPath, item)
	}

	if got := folderConfigForPath([]*FolderConfig{root, nested}, item); got != nested {
		t.Fatalf("nested watch lost to root: %+v", got)
	}

	slash := &FolderConfig{Path: nestedPath + string(os.PathSeparator)}
	if got := folderConfigForPath([]*FolderConfig{slash}, item); got != slash {
		t.Fatalf("trailing-sep watch missed %q", item)
	}
}

func TestRestoreDeleteDelayDefault(t *testing.T) {
	t.Parallel()

	unpack := restoreTestUnpackerr(t)
	now := time.Now()

	for _, rec := range []HistoryRecord{
		{ID: "omitted", Path: "/dl/omitted"},
		{ID: "zero", Path: "/dl/zero", DeleteDelay: "0s"},
		{ID: "explicit", Path: "/dl/explicit", DeleteDelay: "20m"},
		{ID: "disabled", Path: "/dl/disabled", DeleteDelay: "-1s"},
	} {
		rec.Kind = string(starr.Sonarr)
		rec.URL = "http://sonarr:8989"
		rec.Status = EXTRACTED
		rec.Updated = now
		unpack.upsertHistory(rec)
	}

	unpack.restoreQueueFromHistory()

	want := map[string]time.Duration{
		"omitted":  5 * time.Minute,
		"zero":     5 * time.Minute,
		"explicit": 20 * time.Minute,
		"disabled": -time.Second,
	}

	for id, delay := range want {
		got := unpack.Map[id]
		if got == nil || got.DeleteDelay != delay {
			t.Fatalf("%s delay %v, want %s", id, got, delay)
		}
	}
}
