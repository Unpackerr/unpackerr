package unpackerr

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"golift.io/cnfg"
	"golift.io/starr"
)

/* Shared Starr poll/check/have lives in starrpoll.go. Lidarr cue and APE
   settings are applied via starrApp.tweakExtract so the other apps stay no-ops.
*/

// DefaultQueuePageSize is how many queue items we request from each Starr app.
// If you have more than this many items queued.. oof.
// As the queue goes away, more things should get picked up.
const DefaultQueuePageSize = 2000

const (
	// defaultProtocol covers both the legacy "torrent" string and the newer
	// "TorrentDownloadProtocol" class name that Starr apps now emit in their
	// queue API responses. Both strings must be present so that torrents are
	// always processed regardless of which Starr app version is in use.
	defaultProtocol = "torrent,TorrentDownloadProtocol"
	apiKeyMinLength = 32
	// Quotes, braces, and similar break unescaped {{.App}} in webhook JSON templates.
	starrNameMeta = "\"'`\\{}<>"
)

// These are the names used to identify each app.
const (
	FolderString = "Folder"
)

// Application validation errors.
var (
	ErrInvalidURL  = errors.New("provided application URL is invalid")
	ErrInvalidKey  = fmt.Errorf("provided application API Key is invalid, must be at least %d characters", apiKeyMinLength)
	ErrInvalidName = errors.New("instance name must be printable and cannot contain quotes, braces, or angle brackets")
)

func checkStarrName(name string) error {
	for _, r := range name {
		if !unicode.IsPrint(r) || strings.ContainsRune(starrNameMeta, r) {
			return ErrInvalidName
		}
	}

	return nil
}

// skipInvalidApp reports whether a Starr instance should be dropped
// (missing/short URL or API key) rather than failing the operation.
// Startup uses this for every instance. PUT uses it only for env overlay
// slugs that were not in the request body.
func skipInvalidApp(err error) bool {
	return errors.Is(err, ErrInvalidURL) || errors.Is(err, ErrInvalidKey)
}

// Config defines the configuration data used to start the application.
//
//nolint:lll
type Config struct {
	BlockedExtensions StringSlice `json:"blockedExtensions" toml:"blocked_extensions" xml:"blocked_extensions" yaml:"blockedExtensions"`

	Debug         bool                       `json:"debug"             toml:"debug"          xml:"debug"          yaml:"debug"`
	Quiet         bool                       `json:"quiet"             toml:"quiet"          xml:"quiet"          yaml:"quiet"`
	Activity      bool                       `json:"activity"          toml:"activity"       xml:"activity"       yaml:"activity"`
	Parallel      uint                       `json:"parallel"          toml:"parallel"       xml:"parallel"       yaml:"parallel"`
	ErrorStdErr   bool                       `json:"errorStderr"       toml:"error_stderr"   xml:"error_stderr"   yaml:"errorStderr"`
	LogFile       string                     `json:"logFile"           toml:"log_file"       xml:"log_file"       yaml:"logFile"`
	LogFiles      int                        `json:"logFiles"          toml:"log_files"      xml:"log_files"      yaml:"logFiles"`
	LogFileMb     int                        `json:"logFileMb"         toml:"log_file_mb"    xml:"log_file_mb"    yaml:"logFileMb"`
	LogFileMode   string                     `json:"logFileMode"       toml:"log_file_mode"  xml:"log_file_mode"  yaml:"logFileMode"`
	MaxRetries    uint                       `json:"maxRetries"        toml:"max_retries"    xml:"max_retries"    yaml:"maxRetries"`
	RemnantAction string                     `json:"remnantAction"     toml:"remnant_action" xml:"remnant_action" yaml:"remnantAction"`
	FileMode      string                     `json:"fileMode"          toml:"file_mode"      xml:"file_mode"      yaml:"fileMode"`
	DirMode       string                     `json:"dirMode"           toml:"dir_mode"       xml:"dir_mode"       yaml:"dirMode"`
	LogQueues     cnfg.Duration              `json:"logQueues"         toml:"log_queues"     xml:"log_queues"     yaml:"logQueues"`
	Interval      cnfg.Duration              `json:"interval"          toml:"interval"       xml:"interval"       yaml:"interval"`
	Timeout       cnfg.Duration              `json:"timeout"           toml:"timeout"        xml:"timeout"        yaml:"timeout"`
	StartDelay    cnfg.Duration              `json:"startDelay"        toml:"start_delay"    xml:"start_delay"    yaml:"startDelay"`
	RetryDelay    cnfg.Duration              `json:"retryDelay"        toml:"retry_delay"    xml:"retry_delay"    yaml:"retryDelay"`
	Progress      cnfg.Duration              `json:"progress"          toml:"progress"       xml:"progress"       yaml:"progress"`
	KeepHistory   uint                       `json:"keepHistory"       toml:"keep_history"   xml:"keep_history"   yaml:"keepHistory"`
	Passwords     StringSlice                `json:"passwords"         toml:"passwords"      xml:"password"       yaml:"passwords"`
	Webserver     *WebServer                 `json:"webserver"         toml:"webserver"      xml:"webserver"      yaml:"webserver"`
	Lidarr        InstanceMap[LidarrConfig]  `json:"lidarr,omitempty"  toml:"lidarr"         xml:"lidarr"         yaml:"lidarr,omitempty"`
	Radarr        InstanceMap[RadarrConfig]  `json:"radarr,omitempty"  toml:"radarr"         xml:"radarr"         yaml:"radarr,omitempty"`
	Readarr       InstanceMap[ReadarrConfig] `json:"readarr,omitempty" toml:"readarr"        xml:"readarr"        yaml:"readarr,omitempty"`
	Sonarr        InstanceMap[SonarrConfig]  `json:"sonarr,omitempty"  toml:"sonarr"         xml:"sonarr"         yaml:"sonarr,omitempty"`
	Folders       InstanceMap[FolderConfig]  `json:"folder,omitempty"  toml:"folder"         xml:"folder"         yaml:"folder,omitempty"`
	Webhook       InstanceMap[WebhookConfig] `json:"webhook,omitempty" toml:"webhook"        xml:"webhook"        yaml:"webhook,omitempty"`
	Cmdhook       InstanceMap[WebhookConfig] `json:"cmdhook,omitempty" toml:"cmdhook"        xml:"cmdhook"        yaml:"cmdhook,omitempty"`
	Hooks         HooksConfig                `json:"hooks"             toml:"hooks"          xml:"hooks"          yaml:"hooks"`
	Folder        FoldersConfig              `json:"folders"           toml:"folders"        xml:"folders"        yaml:"folders"` // undocumented.
}

// HooksConfig is the global [hooks] table: extra payload IDs and per-event titles.
type HooksConfig struct {
	CustomIDs map[string]string `json:"customIDs" toml:"custom_ids,omitempty" xml:"custom_ids" yaml:"customIDs"`
	Titles    HookTitles        `json:"titles"    toml:"titles,omitempty"     xml:"titles"     yaml:"titles"`
}

// HookTitles is the known extract-event title overrides. Empty keeps Status.Desc().
//
//nolint:lll
type HookTitles struct {
	Waiting          string `json:"waiting"          toml:"waiting,omitempty"          xml:"waiting"          yaml:"waiting"`
	Queued           string `json:"queued"           toml:"queued,omitempty"           xml:"queued"           yaml:"queued"`
	Extracting       string `json:"extracting"       toml:"extracting,omitempty"       xml:"extracting"       yaml:"extracting"`
	ExtractFailed    string `json:"extractfailed"    toml:"extractfailed,omitempty"    xml:"extractfailed"    yaml:"extractfailed"`
	Extracted        string `json:"extracted"        toml:"extracted,omitempty"        xml:"extracted"        yaml:"extracted"`
	Imported         string `json:"imported"         toml:"imported,omitempty"         xml:"imported"         yaml:"imported"`
	Deleting         string `json:"deleting"         toml:"deleting,omitempty"         xml:"deleting"         yaml:"deleting"`
	DeleteFailed     string `json:"deletefailed"     toml:"deletefailed,omitempty"     xml:"deletefailed"     yaml:"deletefailed"`
	Deleted          string `json:"deleted"          toml:"deleted,omitempty"          xml:"deleted"          yaml:"deleted"`
	ExtractedNothing string `json:"extractednothing" toml:"extractednothing,omitempty" xml:"extractednothing" yaml:"extractednothing"`
}

func (u *Unpackerr) watchWorkThread() {
	u.ensureWorkThreads(u.starrAppCount())
}

func (u *Unpackerr) starrAppCount() int {
	return len(u.Lidarr) + len(u.Radarr) + len(u.Readarr) + len(u.Sonarr)
}

// ensureWorkThreads grows the poll worker pool to one per Starr app so a PUT
// that adds apps keeps polling them concurrently. Main loop only.
func (u *Unpackerr) ensureWorkThreads(count int) {
	if count < 1 {
		count = 1
	}

	for u.workThreads < count {
		u.workThreads++

		go func() {
			for funcs := range u.workChan {
				for _, fn := range funcs {
					fn()
				}
			}
		}()
	}
}

// retrieveAppQueues polls all the starr app queues. At the same time.
// Then calls the check methods to scan their queue contents for changes.
// The app lists cannot change underneath this: a config PUT applies on this
// same goroutine, and it is parked in wait.Wait() until every poll returns.
func (u *Unpackerr) retrieveAppQueues(now time.Time) {
	wait := sync.WaitGroup{}
	wait.Add(u.starrAppCount())
	enqueueStarrPoll[LidarrConfig, *LidarrConfig](u, u.Lidarr, starr.Lidarr, now, &wait)
	enqueueStarrPoll[RadarrConfig, *RadarrConfig](u, u.Radarr, starr.Radarr, now, &wait)
	enqueueStarrPoll[ReadarrConfig, *ReadarrConfig](u, u.Readarr, starr.Readarr, now, &wait)
	enqueueStarrPoll[SonarrConfig, *SonarrConfig](u, u.Sonarr, starr.Sonarr, now, &wait)

	wait.Wait()
	// These are not thread safe because they call saveCompletedDownload.
	checkStarrQueue[LidarrConfig, *LidarrConfig](u, u.Lidarr, starr.Lidarr, now)
	checkStarrQueue[RadarrConfig, *RadarrConfig](u, u.Radarr, starr.Radarr, now)
	checkStarrQueue[ReadarrConfig, *ReadarrConfig](u, u.Readarr, starr.Readarr, now)
	checkStarrQueue[SonarrConfig, *SonarrConfig](u, u.Sonarr, starr.Sonarr, now)
	u.sweepForgotten()
}

// validateApps is broken-out into this file to make adding new apps easier.
func (u *Unpackerr) validateApps() error {
	for _, validate := range []func() error{
		u.validateRemnantAction,
		func() error { return validateBlockedExtensions(u.BlockedExtensions) },
		func() error { return validateStarrList[LidarrConfig, *LidarrConfig](u, u.Lidarr, starr.Lidarr) },
		func() error { return validateStarrList[RadarrConfig, *RadarrConfig](u, u.Radarr, starr.Radarr) },
		func() error { return validateStarrList[ReadarrConfig, *ReadarrConfig](u, u.Readarr, starr.Readarr) },
		func() error { return validateStarrList[SonarrConfig, *SonarrConfig](u, u.Sonarr, starr.Sonarr) },
		u.validateFolders,
		u.validateHooks,
	} {
		if err := validate(); err != nil {
			return err
		}
	}

	seen := make(map[string]string)
	warnDuplicateStarrNames[LidarrConfig, *LidarrConfig](u, seen, starr.Lidarr, u.Lidarr)
	warnDuplicateStarrNames[RadarrConfig, *RadarrConfig](u, seen, starr.Radarr, u.Radarr)
	warnDuplicateStarrNames[ReadarrConfig, *ReadarrConfig](u, seen, starr.Readarr, u.Readarr)
	warnDuplicateStarrNames[SonarrConfig, *SonarrConfig](u, seen, starr.Sonarr, u.Sonarr)

	for _, validate := range []func() error{
		u.validateCmdhook,
		u.validateWebhook,
	} {
		if err := validate(); err != nil {
			u.Errorf("Config Warning: %v", err)
		}
	}

	return nil
}

func (u *Unpackerr) haveQitem(name string, app starr.App) bool {
	switch app {
	case starr.Lidarr:
		return haveStarrQitem[LidarrConfig, *LidarrConfig](u.Lidarr, name)
	case starr.Radarr:
		return haveStarrQitem[RadarrConfig, *RadarrConfig](u.Radarr, name)
	case starr.Readarr:
		return haveStarrQitem[ReadarrConfig, *ReadarrConfig](u.Readarr, name)
	case starr.Sonarr:
		return haveStarrQitem[SonarrConfig, *SonarrConfig](u.Sonarr, name)
	default:
		return false
	}
}

var errBlockedExtension = errors.New("blocked_extensions must contain individual file extensions such as exe or .lnk")

func validateBlockedExtensions(extensions []string) error {
	for _, extension := range extensions {
		ext := strings.TrimPrefix(strings.TrimSpace(extension), ".")
		if ext == "" || strings.ContainsAny(ext, "./\\:*?[] ,") || strings.IndexFunc(ext, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: %q", errBlockedExtension, extension)
		}
	}

	return nil
}

// StringSlice allows a special environment variable unmarshaller for a lot of strings.
type StringSlice []string

// UnmarshalENV turns environment variables into a string slice.
func (slice *StringSlice) UnmarshalENV(_, envval string) error {
	if envval == "" {
		return nil
	}

	*slice = splitCommaList(envval)

	return nil
}

// splitCommaList is the Starr paths form from before indexed PATHS_0 names:
// UN_SONARR_0_PATHS=/downloads,/mnt/tv.
func splitCommaList(envval string) []string {
	envval = strings.Trim(envval, `["',] `)
	vals := strings.Split(envval, ",")
	out := make([]string, len(vals))

	for idx, val := range vals {
		out[idx] = strings.TrimSpace(val)
	}

	return out
}

func (slice *StringSlice) MarshalENV(tag string) (map[string]string, error) {
	return map[string]string{tag: strings.Join(*slice, ",")}, nil
}

func buildStatusReason(status string, messages []*starr.StatusMessage) string {
	var output string

	for idx := range messages {
		for _, msg := range messages[idx].Messages {
			if output != "" {
				output += "; "
			}

			output += msg
		}
	}

	return status + ": " + output
}
