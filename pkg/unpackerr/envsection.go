package unpackerr

import (
	"strings"

	"golift.io/cnfg"
)

// These wrappers keep the same xml tags as Config so cnfg.MarshalENV
// produces the env names for one section.
type generalEnvConfig struct {
	Debug         bool          `xml:"debug"`
	Quiet         bool          `xml:"quiet"`
	Activity      bool          `xml:"activity"`
	Parallel      uint          `xml:"parallel"`
	ErrorStdErr   bool          `xml:"error_stderr"`
	LogFile       string        `xml:"log_file"`
	LogFiles      int           `xml:"log_files"`
	LogFileMb     int           `xml:"log_file_mb"`
	LogFileMode   string        `xml:"log_file_mode"`
	MaxRetries    uint          `xml:"max_retries"`
	RemnantAction string        `xml:"remnant_action"`
	FileMode      string        `xml:"file_mode"`
	DirMode       string        `xml:"dir_mode"`
	LogQueues     cnfg.Duration `xml:"log_queues"`
	Interval      cnfg.Duration `xml:"interval"`
	Timeout       cnfg.Duration `xml:"timeout"`
	StartDelay    cnfg.Duration `xml:"start_delay"`
	RetryDelay    cnfg.Duration `xml:"retry_delay"`
	Progress      cnfg.Duration `xml:"progress"`
	KeepHistory   uint          `xml:"keep_history"`
	Passwords     StringSlice   `xml:"password"`
}

type webserverEnvConfig struct {
	Webserver *WebServer `xml:"webserver"`
}

type sonarrEnvConfig struct {
	Sonarr InstanceMap[SonarrConfig] `xml:"sonarr"`
}

type radarrEnvConfig struct {
	Radarr InstanceMap[RadarrConfig] `xml:"radarr"`
}

type lidarrEnvConfig struct {
	Lidarr InstanceMap[LidarrConfig] `xml:"lidarr"`
}

type readarrEnvConfig struct {
	Readarr InstanceMap[ReadarrConfig] `xml:"readarr"`
}

type foldersEnvConfig struct {
	Folders InstanceMap[FolderConfig] `xml:"folder"`
	Folder  FoldersConfig             `xml:"folders"`
}

type hooksEnvConfig struct {
	Hooks HooksConfig `xml:"hooks"`
}

type webhookEnvConfig struct {
	Webhook InstanceMap[WebhookConfig] `xml:"webhook"`
}

type cmdhookEnvConfig struct {
	Cmdhook InstanceMap[WebhookConfig] `xml:"cmdhook"`
}

// envOwners maps each used env suffix to the config section whose Go fields
// produced that key. Unknown keys stay admin-only.
func envOwners(cfg *Config, used map[string]string) map[string]ConfigSection {
	owners := make(map[string]ConfigSection, len(used))
	if cfg == nil || len(used) == 0 {
		return owners
	}

	for _, section := range ConfigSections() {
		keys := sectionEnvKeys(cfg, section)
		for key := range used {
			if ownsEnvKey(keys, key) {
				owners[key] = section
			}
		}
	}

	return owners
}

func sectionEnvKeys(cfg *Config, section ConfigSection) map[string]bool {
	pairs, err := cnfg.MarshalENV(sectionEnvValue(cfg, section), "")
	if err != nil {
		return map[string]bool{}
	}

	keys := make(map[string]bool, len(pairs))
	for key := range pairs {
		keys[key] = true
	}

	return keys
}

func sectionEnvValue(cfg *Config, section ConfigSection) any {
	switch section {
	case SectionGeneral:
		return &generalEnvConfig{
			Debug:         cfg.Debug,
			Quiet:         cfg.Quiet,
			Activity:      cfg.Activity,
			Parallel:      cfg.Parallel,
			ErrorStdErr:   cfg.ErrorStdErr,
			LogFile:       cfg.LogFile,
			LogFiles:      cfg.LogFiles,
			LogFileMb:     cfg.LogFileMb,
			LogFileMode:   cfg.LogFileMode,
			MaxRetries:    cfg.MaxRetries,
			RemnantAction: cfg.RemnantAction,
			FileMode:      cfg.FileMode,
			DirMode:       cfg.DirMode,
			LogQueues:     cfg.LogQueues,
			Interval:      cfg.Interval,
			Timeout:       cfg.Timeout,
			StartDelay:    cfg.StartDelay,
			RetryDelay:    cfg.RetryDelay,
			Progress:      cfg.Progress,
			KeepHistory:   cfg.KeepHistory,
			Passwords:     cfg.Passwords,
		}
	case SectionWebserver:
		return &webserverEnvConfig{Webserver: cfg.Webserver}
	case SectionSonarr:
		return &sonarrEnvConfig{Sonarr: cfg.Sonarr}
	case SectionRadarr:
		return &radarrEnvConfig{Radarr: cfg.Radarr}
	case SectionLidarr:
		return &lidarrEnvConfig{Lidarr: cfg.Lidarr}
	case SectionReadarr:
		return &readarrEnvConfig{Readarr: cfg.Readarr}
	case SectionFolders:
		return &foldersEnvConfig{Folders: cfg.Folders, Folder: cfg.Folder}
	case SectionHooks:
		return &hooksEnvConfig{Hooks: cfg.Hooks}
	case SectionWebhooks:
		return &webhookEnvConfig{Webhook: cfg.Webhook}
	case SectionCmdhooks:
		return &cmdhookEnvConfig{Cmdhook: cfg.Cmdhook}
	default:
		return &struct{}{}
	}
}

// ownsEnvKey accepts the marshaled name and the bare or indexed slice form
// cnfg also reads, such as PASSWORD and PASSWORD_0.
func ownsEnvKey(keys map[string]bool, key string) bool {
	if keys[key] {
		return true
	}

	for candidate := range keys {
		if indexEnvChild(key, candidate) || indexEnvChild(candidate, key) {
			return true
		}
	}

	return false
}

func indexEnvChild(key, base string) bool {
	rest, ok := strings.CutPrefix(key, base+"_")
	if !ok || rest == "" {
		return false
	}

	head, _, _ := strings.Cut(rest, "_")

	return digitsOnly(head)
}
