package unpackerr

import (
	"net/http"

	"github.com/Unpackerr/unpackerr/pkg/hooks"
	"golift.io/cnfg"
)

// generalConfig is the top-level Config fields that are not nested app lists.
type generalConfig struct {
	BlockedExtensions StringSlice `json:"blockedExtensions"`

	Debug         bool          `json:"debug"`
	Quiet         bool          `json:"quiet"`
	Activity      bool          `json:"activity"`
	Parallel      uint          `json:"parallel"`
	ErrorStdErr   bool          `json:"errorStderr"`
	LogFile       string        `json:"logFile"`
	LogFiles      int           `json:"logFiles"`
	LogFileMb     int           `json:"logFileMb"`
	LogFileMode   string        `json:"logFileMode"`
	MaxRetries    uint          `json:"maxRetries"`
	RemnantAction string        `json:"remnantAction"`
	FileMode      string        `json:"fileMode"`
	DirMode       string        `json:"dirMode"`
	LogQueues     cnfg.Duration `json:"logQueues"`
	Interval      cnfg.Duration `json:"interval"`
	Timeout       cnfg.Duration `json:"timeout"`
	StartDelay    cnfg.Duration `json:"startDelay"`
	RetryDelay    cnfg.Duration `json:"retryDelay"`
	Progress      cnfg.Duration `json:"progress"`
	KeepHistory   uint          `json:"keepHistory"`
	Passwords     StringSlice   `json:"passwords"`
}

// foldersConfigAPI is the event buffer plus the watch list.
type foldersConfigAPI struct {
	Buffer uint                      `json:"buffer"`
	Folder InstanceMap[FolderConfig] `json:"folder"`
}

func (u *Unpackerr) requireConfigPerm(write bool, next http.HandlerFunc) http.HandlerFunc {
	return u.requireAuth(func(response http.ResponseWriter, request *http.Request) {
		section := ConfigSection(request.PathValue("section"))
		if !KnownSection(section) {
			writeJSON(response, http.StatusNotFound, map[string]string{"error": "unknown section"})
			return
		}

		perm := PermReadConfig(section)
		if write {
			perm = PermWriteConfig(section)
		}

		info, _ := request.Context().Value(authCtxKey).(authInfo)
		if !info.allows(perm) {
			writeJSON(response, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}

		// The webserver section holds API keys, roles, upstreams, and pprof.
		// A custom role with config:webserver:write still cannot change it.
		if write && section == SectionWebserver && !info.allows(PermAll) {
			writeJSON(response, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}

		next(response, request)
	})
}

func (u *Unpackerr) configGetHandler(response http.ResponseWriter, request *http.Request) {
	section := ConfigSection(request.PathValue("section"))
	if section == SectionWebserver {
		web := publicWebserver(u.cloneFileWebserver())
		writeJSON(response, http.StatusOK, redactAPIKeysUnlessAll(request, web))

		return
	}

	// fileConfig is snapshotted in unmarshalConfig whether or not a file was found.
	u.configMu.RLock()
	cfg := cloneConfig(u.fileConfig)
	u.configMu.RUnlock()

	payload := configSectionFrom(cfg, section)
	writeJSON(response, http.StatusOK, payload)
}

func (u *Unpackerr) configGetLiveHandler(response http.ResponseWriter, request *http.Request) {
	section := ConfigSection(request.PathValue("section"))
	if section == SectionWebserver {
		writeJSON(response, http.StatusOK, redactAPIKeysUnlessAll(request, publicWebserver(u.cloneLiveWebserver())))
		return
	}

	// Live Config belongs to the main loop; snapshot it there.
	var payload any

	err := u.onMainLoop(request.Context(), func() error {
		if section == SectionGeneral {
			payload = u.liveGeneralConfig()
			return nil
		}

		cfg := cloneConfig(u.Config)
		redactLiveSecrets(cfg)
		payload = configSectionFrom(cfg, section)

		return nil
	})
	if err != nil {
		writeJSON(response, http.StatusGatewayTimeout, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(response, http.StatusOK, payload)
}

// configSectionFrom picks one section. requireConfigPerm already 404s unknown names.
func configSectionFrom(cfg *Config, section ConfigSection) any {
	switch section {
	case SectionGeneral:
		return generalConfigFrom(cfg)
	case SectionWebserver:
		if cfg.Webserver == nil {
			return &WebServer{}
		}

		return cfg.Webserver
	case SectionSonarr:
		return emptyIfNilMap(cfg.Sonarr)
	case SectionRadarr:
		return emptyIfNilMap(cfg.Radarr)
	case SectionLidarr:
		return emptyIfNilMap(cfg.Lidarr)
	case SectionReadarr:
		return emptyIfNilMap(cfg.Readarr)
	case SectionFolders:
		return foldersConfigFrom(cfg)
	case SectionHooks:
		return hooksConfigFrom(cfg)
	case SectionWebhooks:
		return emptyIfNilMap(cfg.Webhook)
	case SectionCmdhooks:
		return emptyIfNilMap(cfg.Cmdhook)
	default:
		return nil
	}
}

func generalConfigFrom(cfg *Config) generalConfig {
	return generalConfig{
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
		Passwords:     emptyIfNil(cfg.Passwords),

		BlockedExtensions: emptyIfNil(cfg.BlockedExtensions),
	}
}

func (u *Unpackerr) liveGeneralConfig() generalConfig {
	cfg := generalConfigFrom(u.Config)
	if u.livePasswords != nil {
		cfg.Passwords = emptyIfNil(append(StringSlice(nil), u.livePasswords...))
	}

	return cfg
}

// redactAPIKeysUnlessAll blanks webserver API key secrets unless the caller has *.
// Starr API keys are not webserver.APIKeys and stay visible to config:*:read.
func redactAPIKeysUnlessAll(request *http.Request, web *WebServer) *WebServer {
	info, _ := request.Context().Value(authCtxKey).(authInfo)
	if web == nil || info.allows(PermAll) {
		return web
	}

	for idx := range web.APIKeys {
		web.APIKeys[idx].Key = ""
	}

	return web
}

func publicWebserver(web *WebServer) *WebServer {
	if web == nil {
		return web
	}

	web.UIPassword = publicCryptPass(web.UIPassword)

	return web
}

func foldersConfigFrom(cfg *Config) foldersConfigAPI {
	return foldersConfigAPI{
		Buffer: cfg.Folder.Buffer,
		Folder: emptyIfNilMap(cfg.Folders),
	}
}

func hooksConfigFrom(cfg *Config) HooksConfig {
	return HooksConfig{
		CustomIDs: emptyIfNilMap(cfg.Hooks.CustomIDs),
		Titles:    cfg.Hooks.Titles,
	}
}

func emptyIfNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}

	return list
}

// redactLiveSecrets blanks instance secrets on a cloned live Config. File GET
// still shows file-owned keys; live GET does not leak env (or file) secrets.
func redactLiveSecrets(cfg *Config) {
	if cfg == nil {
		return
	}

	redactLiveStarr[SonarrConfig, *SonarrConfig](cfg.Sonarr)
	redactLiveStarr[RadarrConfig, *RadarrConfig](cfg.Radarr)
	redactLiveStarr[LidarrConfig, *LidarrConfig](cfg.Lidarr)
	redactLiveStarr[ReadarrConfig, *ReadarrConfig](cfg.Readarr)
	redactHookSecrets(cfg.Webhook)
	redactHookSecrets(cfg.Cmdhook)
}

func redactLiveStarr[T any, P starrApp[T]](items InstanceMap[T]) {
	for _, item := range items {
		if item == nil {
			continue
		}

		conf := asStarr[T, P](item).conf()
		conf.APIKey = ""
		conf.Password = ""
		conf.HTTPPass = ""
	}
}

func redactHookSecrets(items InstanceMap[WebhookConfig]) {
	for _, hook := range items {
		if hook != nil {
			hook.Token = ""
			hooks.RedactHeaderSecrets(hook.Headers)
		}
	}
}
