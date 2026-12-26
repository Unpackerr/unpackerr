package unpackerr

import (
	"reflect"
	"strings"
)

// envOwners maps each used env suffix to the config section whose Config field
// owns that key. Matching uses the field's xml tag, so ownership does not
// depend on the current value, omitempty, or later config edits.
func envOwners(used map[string]string) map[string]ConfigSection {
	owners := make(map[string]ConfigSection, len(used))
	fields := configEnvFields()

	for key := range used {
		if section, ok := sectionForEnvKey(fields, key); ok {
			owners[key] = section
		}
	}

	return owners
}

type configEnvField struct {
	tag     string
	section ConfigSection
}

func configEnvFields() []configEnvField {
	var fields []configEnvField

	for field := range reflect.TypeFor[Config]().Fields() {
		if field.PkgPath != "" {
			continue
		}

		tag, _, _ := strings.Cut(field.Tag.Get("xml"), ",")
		if tag == "" || tag == "-" {
			continue
		}

		fields = append(fields, configEnvField{
			tag:     strings.ToUpper(tag),
			section: sectionForConfigField(tag),
		})
	}

	return fields
}

func sectionForConfigField(tag string) ConfigSection {
	switch tag {
	case "sonarr":
		return SectionSonarr
	case "radarr":
		return SectionRadarr
	case "lidarr":
		return SectionLidarr
	case "readarr":
		return SectionReadarr
	case "folder", "folders":
		return SectionFolders
	case "webhook":
		return SectionWebhooks
	case "cmdhook":
		return SectionCmdhooks
	case "hooks":
		return SectionHooks
	case "webserver":
		return SectionWebserver
	default:
		return SectionGeneral
	}
}

func sectionForEnvKey(fields []configEnvField, key string) (ConfigSection, bool) {
	name := strings.ToUpper(key)
	best := -1

	var section ConfigSection

	for idx, field := range fields {
		if name != field.tag && !strings.HasPrefix(name, field.tag+"_") {
			continue
		}

		if best < 0 || len(field.tag) > len(fields[best].tag) {
			best = idx
			section = field.section
		}
	}

	if best < 0 {
		return "", false
	}

	return section, true
}
