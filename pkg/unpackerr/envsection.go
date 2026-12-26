package unpackerr

import (
	"reflect"
	"strings"
)

// envSection maps an env suffix such as SONARR_0_URL to the config section
// that owns it. Unknown keys are admin-only.
func envSection(suffix string) (ConfigSection, bool) {
	name := strings.ToUpper(suffix)

	switch {
	case strings.HasPrefix(name, "SONARR_"):
		return SectionSonarr, true
	case strings.HasPrefix(name, "RADARR_"):
		return SectionRadarr, true
	case strings.HasPrefix(name, "LIDARR_"):
		return SectionLidarr, true
	case strings.HasPrefix(name, "READARR_"):
		return SectionReadarr, true
	case strings.HasPrefix(name, "FOLDER_"), strings.HasPrefix(name, "FOLDERS_"):
		return SectionFolders, true
	case strings.HasPrefix(name, "WEBHOOK_"):
		return SectionWebhooks, true
	case strings.HasPrefix(name, "CMDHOOK_"):
		return SectionCmdhooks, true
	case strings.HasPrefix(name, "HOOKS_"):
		return SectionHooks, true
	case strings.HasPrefix(name, "WEBSERVER_"):
		return SectionWebserver, true
	case generalEnvKeys()[name]:
		return SectionGeneral, true
	default:
		return "", false
	}
}

func generalEnvKeys() map[string]bool {
	keys := make(map[string]bool)
	collectGeneralEnvKeys(reflect.TypeFor[Config](), keys)

	return keys
}

func collectGeneralEnvKeys(typ reflect.Type, keys map[string]bool) {
	for field := range typ.Fields() {
		if field.PkgPath != "" {
			continue
		}

		tag := field.Tag.Get("xml")

		name, _, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			continue
		}

		switch name {
		case "webserver", "lidarr", "radarr", "readarr", "sonarr", "folder", "webhook", "cmdhook", "hooks", "folders":
			continue
		}

		upper := strings.ToUpper(name)
		keys[upper] = true

		// Indexed env forms such as PASSWORDS_0 and PASSWORD_0.
		if field.Type.Kind() == reflect.Slice {
			keys[upper+"S"] = true
		}
	}
}
