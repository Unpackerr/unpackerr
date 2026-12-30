package unpackerr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxActionBody = 4096

var (
	errQueueNotFound       = errors.New("queue item not found")
	errQueueNotFailed      = errors.New("queue item is not extractfailed")
	errQueueNotForgettable = errors.New("queue item is still in progress")
	errMissingID           = errors.New("id is required")
)

type idRequest struct {
	ID string `json:"id"`
}

func readIDRequest(response http.ResponseWriter, request *http.Request) (string, bool) {
	var body idRequest

	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, maxActionBody))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&body); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return "", false
	}

	switch err := decoder.Decode(&struct{}{}); {
	case errors.Is(err, io.EOF):
		if strings.TrimSpace(body.ID) == "" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"error": errMissingID.Error()})
			return "", false
		}

		return body.ID, true
	case err != nil:
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return "", false
	default:
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": errExtraJSON.Error()})
		return "", false
	}
}

func (u *Unpackerr) queueRetryHandler(response http.ResponseWriter, request *http.Request) {
	itemID, ok := readIDRequest(response, request)
	if !ok {
		return
	}

	if err := u.onMainLoop(request.Context(), func() error { return u.retryQueueID(itemID) }); err != nil {
		writeQueueActionError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "id": itemID})
}

func (u *Unpackerr) queueForgetHandler(response http.ResponseWriter, request *http.Request) {
	itemID, ok := readIDRequest(response, request)
	if !ok {
		return
	}

	if err := u.onMainLoop(request.Context(), func() error { return u.forgetQueueID(itemID) }); err != nil {
		writeQueueActionError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "id": itemID})
}

func (u *Unpackerr) historyClearHandler(response http.ResponseWriter, _ *http.Request) {
	if err := u.clearHistory(); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(response, http.StatusOK, map[string]string{"status": "ok"})
}

func (u *Unpackerr) historyDeleteHandler(response http.ResponseWriter, request *http.Request) {
	itemID, ok := readIDRequest(response, request)
	if !ok {
		return
	}

	switch err := u.deleteHistoryID(itemID); {
	case errors.Is(err, errHistoryNotFound):
		writeJSON(response, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, errHistoryInFlight):
		writeJSON(response, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(response, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "id": itemID})
	}
}

func writeQueueActionError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errQueueNotFound):
		writeJSON(response, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, errQueueNotFailed), errors.Is(err, errQueueNotForgettable):
		writeJSON(response, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		writeJSON(response, http.StatusGatewayTimeout, map[string]string{"error": err.Error()})
	default:
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

// retryQueueID runs on the main loop; History.mu covers the HTTP readers of Map.
func (u *Unpackerr) retryQueueID(itemID string) error {
	now := time.Now()

	u.lockHistory()
	defer u.unlockHistory()

	item, ok := u.Map[itemID]
	if !ok || item == nil {
		return errQueueNotFound
	}

	if item.Status != EXTRACTFAILED {
		return errQueueNotFailed
	}

	if item.App == FolderString {
		return u.retryFolderLocked(itemID, item, now)
	}

	u.Retries++
	item.Retries++
	item.NoRetry = false
	item.Status = WAITING
	item.Updated = now

	u.notifyQueueLocked()

	return nil
}

// retryFolderLocked restarts a watched-folder extract as a fresh cycle so the
// queue/history retry count matches folder.Retries (not leftover auto-retries).
func (u *Unpackerr) retryFolderLocked(itemID string, item *Extract, now time.Time) error {
	folder, ok := u.folders.Folders[itemID]
	if !ok {
		return errQueueNotFound
	}

	folder.Status = WAITING
	folder.NoRetry = false
	folder.Retries = 0
	folder.Updated = now
	item.NoRetry = false
	item.Retries = 0
	item.Status = WAITING
	item.Updated = now

	u.maybeRecordHistory(itemID, item)
	u.notifyQueueLocked()

	return nil
}

// forgetQueueID drops a terminal queue item. In-progress extracts return
// errQueueNotForgettable (HTTP 409); Starr titles get a tombstone until they
// leave the upstream queue so a poll cannot recreate them.
func (u *Unpackerr) forgetQueueID(itemID string) error {
	_, watched := u.folders.Folders[itemID]

	if err := u.forgetQueueItem(itemID); err != nil {
		return err
	}

	if watched {
		u.folders.Done(itemID) // reads the disk, so not while holding History.mu.
	}

	return nil
}

func (u *Unpackerr) forgetQueueItem(itemID string) error {
	u.lockHistory()
	defer u.unlockHistory()

	item, ok := u.Map[itemID]
	if !ok || item == nil {
		return errQueueNotFound
	}

	if !isDurableHistory(item.Status) {
		return errQueueNotForgettable
	}

	if item.Status == DELETED {
		u.Finished++
	}

	if item.Status == IMPORTED {
		u.Printf("[%s] User forgot imported item; skipping file cleanup: %s (%s)",
			item.Label(), itemID, item.Path)
	}

	u.deleteExtract(itemID)

	if item.App != FolderString {
		u.forgotten[itemID] = struct{}{}
	}

	// Extraction start removed the watch. Removing it again makes a poller report the item as new.
	delete(u.folders.Folders, itemID)

	u.markHistoryForgotten(itemID)
	u.notifyQueueLocked()

	return nil
}

func (u *Unpackerr) isForgotten(id string) bool {
	_, ok := u.forgotten[id]
	return ok
}

func (u *Unpackerr) sweepForgotten() {
	u.lockHistory()
	defer u.unlockHistory()

	if !u.allStarrSnapshotsReady() {
		// nil Queue is "never polled", not proof the title is gone.
		return
	}

	for itemID := range u.forgotten {
		if haveStarrQitem(u.Lidarr, itemID) || haveStarrQitem(u.Radarr, itemID) ||
			haveStarrQitem(u.Readarr, itemID) || haveStarrQitem(u.Sonarr, itemID) {
			continue
		}

		delete(u.forgotten, itemID)
	}
}
