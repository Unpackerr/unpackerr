package hooks

import (
	"strings"

	"github.com/Unpackerr/unpackerr/pkg/extract"
)

// ntfyPublishHeaders are the topic-URL fields ntfy does not read from a JSON body.
// A custom template posts its own body and does not get these headers.
func ntfyPublishHeaders(hook *Config, payload *Payload) map[string]string {
	if hook == nil || payload == nil {
		return nil
	}

	if Detect(hook.TempName, hook.URL, hook.TmplPath).Name != ProfileNtfy {
		return nil
	}

	priority := "3"
	tags := "unpackerr,white_check_mark"

	if ntfyFailure(payload.Event) {
		priority = "5"
		tags = "unpackerr,warning"
	}

	return map[string]string{
		"Title":    cleanHeaderValue(ntfyTitle(hook, payload)),
		"Priority": priority,
		"Tags":     tags,
		"Markdown": "yes",
	}
}

func ntfyFailure(event extract.Status) bool {
	return event == extract.EXTRACTFAILED || event == extract.DELETEFAILED
}

func ntfyTitle(hook *Config, payload *Payload) string {
	name := "Unpackerr"
	if trimmed := strings.TrimSpace(hook.Nickname); trimmed != "" {
		name = trimmed
	}

	return name + ": " + payload.Title()
}

func cleanHeaderValue(value string) string {
	return strings.Map(func(char rune) rune {
		if char == '\r' || char == '\n' {
			return ' '
		}

		if char < 0x20 || char == 0x7f {
			return -1
		}

		return char
	}, value)
}
