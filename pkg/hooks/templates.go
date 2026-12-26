package hooks

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/Unpackerr/unpackerr/pkg/extract"
	"golift.io/cnfg"
	"golift.io/starr"
)

// Payload defines the data sent to notifarr.com (and other) webhooks.
type Payload struct {
	Path      string            `json:"path"`                                // Path for the extracted item.
	App       starr.App         `json:"app"`                                 // Application Triggering Event
	IDs       map[string]any    `json:"ids,omitempty"`                       // Arbitrary IDs from each app.
	CustomIDs map[string]string `json:"customIDs,omitempty" xml:"custom_id"` // User IDs from [hooks].custom_ids.
	Event     extract.Status    `json:"unpackerr_eventtype"`                 // The type of the event.
	Time      time.Time         `json:"time"`                                // Time of this event.
	Data      *XtractPayload    `json:"data,omitempty"`                      // Payload from extraction process.
	Config    *Config           `json:"-"`                                   // Payload from extraction process.
	// Application Metadata.
	Retries    uint      `json:"retries"`              // Extract retry count for this item.
	EventTitle string    `json:"eventTitle,omitempty"` // English (or customized) event title.
	Go         string    `json:"go"`                   // Version of go compiled with
	OS         string    `json:"os"`                   // Operating system: linux, windows, darwin
	Arch       string    `json:"arch"`                 // Architecture: amd64, armhf
	Version    string    `json:"version"`              // Application Version
	Revision   string    `json:"revision"`             // Application Revision
	Branch     string    `json:"branch"`               // Branch built from.
	Started    time.Time `json:"started"`              // App start time.
}

// Title is EventTitle, or Event.Desc() when that override is empty.
func (p *Payload) Title() string {
	if p == nil {
		return ""
	}

	if title := strings.TrimSpace(p.EventTitle); title != "" {
		return title
	}

	return p.Event.Desc()
}

// XtractPayload is a rewrite of xtractr.Response.
type XtractPayload struct {
	Error    string        `json:"error,omitempty"`    // error only during extractfailed
	Archive  []string      `json:"archive,omitempty"`  // list of all archive files extracted
	Archives StringSlice   `json:"archives,omitempty"` // list of all archive files extracted
	Files    StringSlice   `json:"files,omitempty"`    // list of all files extracted
	File     []string      `json:"file,omitempty"`     // list of all files extracted
	Start    time.Time     `json:"start"`              // start time of extraction
	Output   string        `json:"output,omitempty"`   // temporary items folder
	Bytes    uint64        `json:"bytes,omitempty"`    // Bytes written
	Elapsed  cnfg.Duration `json:"elapsed"`            // Duration as a string: 5m32s
	Queue    int           `json:"queue,omitempty"`    // Extraction Queue Size
}

// WebhookTemplateNotifiarr is the default template
// when not using discord.com (below), or a custom template file.
const WebhookTemplateNotifiarr = `{
  "path": {{encode .Path}},
  "app": {{encode .App}},
  "ids": {
    {{$s := separator ",\n"}}{{range $key, $value := .IDs}}{{call $s}}{{encode $key}}: {{encode $value}}{{end}}
  },
{{ if .CustomIDs }}  "customIDs": {
    {{$s := separator ",\n"}}{{range $key, $value := .CustomIDs}}{{call $s}}{{encode $key}}: {{encode $value}}{{end}}
  },
{{ end }}  "unpackerr_eventtype": "{{.Event}}",
  "retries": {{.Retries}},
  "eventTitle": {{encode .Title}},
  "time": "{{.Time}}",
{{ if .Data }}    "data": {
    "error": {{encode .Data.Error}},
    "archives": [{{$s := separator ","}}{{range $index, $value := .Data.Archives}}{{call $s}}{{encode $value}}{{end}}],
    "files": [{{$s := separator ","}}{{range $index, $value := .Data.Files}}{{call $s}}{{encode $value}}{{end}}],
    "start": "{{.Data.Start}}",
    "tmp_folder": {{encode .Data.Output}},
    "bytes": "{{.Data.Bytes}}",
    "elapsed": "{{.Data.Elapsed}}"
    },
{{ end }}    "go_version": "{{.Go}}",
  "os": "{{.OS}}",
  "arch": "{{.Arch}}",
  "version": "{{.Version}}",
  "revision": "{{.Revision}}",
  "branch": "{{.Branch}}",
  "started": "{{.Started}}"
}
`

const WebhookTemplateTelegram = `{
  "chat_id": {{encode (nickname)}},
  "parse_mode": "HTML",
  "disable_web_page_preview": true,
  "text": "<b><a href=\"https://github.com/Unpackerr/unpackerr/releases\">Unpackerr</a></b>: ` +
	`{{rawencode (htmlencode .Title) -}}
    \n<b>Title</b>: {{rawencode (htmlencode (index .IDs "title")) -}}
    \n<b>App</b>: {{rawencode (htmlencode .App) -}}
    \n\n<b>Path</b>: <code>{{rawencode (htmlencode .Path)}}</code>
  {{- if .Data }}\n
    {{- if .Data.Elapsed.Duration}}\n <b>Elapsed</b>: {{.Data.Elapsed}}{{end -}}
    {{ if .Data.Archives}}\n <b>Archives</b>: {{len .Data.Archives}}{{end -}}
    {{ if .Data.Files}}\n <b>Files</b>: {{len .Data.Files}}{{end -}}
    {{ if .Data.Bytes}}\n <b>Size</b>: {{humanbytes .Data.Bytes}}{{end -}}
    {{ if and (gt .Event 1) (lt .Event 5)}}\n <b>Queue</b>: {{.Data.Queue}}{{end -}}
    {{ if .Data.Error}}\n\n <b>ERROR</b>: <pre>{{rawencode (htmlencode .Data.Error)}}</pre>\n{{end -}}
  {{end -}}"
}
`

// The extra spaces before the newlines here are required to make this look good on web and on android.

const WebhookTemplateGotify = `{
  "title": {{encode (print (or (nickname) "Unpackerr") ": " .Title)}},
  "message": "**App**: {{rawencode .App}}  \n` +
	`**Name**: {{rawencode (index .IDs "title")}}  \n**Path**: {{rawencode .Path -}}
    {{ if .Data.Elapsed.Duration }}  \n**Elapsed**: {{.Data.Elapsed}}{{end -}}
    {{ if .Data.Archives }}  \n**RARs**: {{len .Data.Archives}}{{end -}}
    {{ if .Data.Files }}  \n**Files**: {{len .Data.Files}}{{end -}}
    {{ if .Data.Bytes }}  \n**Bytes**: {{humanbytes .Data.Bytes}}{{end -}}
    {{ if and (gt .Event 1) (lt .Event 5) }}  \n**Queue**: {{.Data.Queue}}{{end -}}
    {{ if .Data.Error}}  \n**ERROR**:\n~~~\n{{rawencode .Data.Error}}\n~~~{{end}}",
  "extras": {
    "client::display": {
      "contentType": "text/markdown"
    },
    "client::notification": {
      "click": {
          "url": ""
      },
      "bigImageUrl": ""
    }
  }
}
`

// WebhookTemplateDiscord is used when sending a webhook to discord.com.
const WebhookTemplateDiscord = `{
  "username": {{encode (nickname)}},
  "avatar_url": "https://unpackerr.zip/img/icon.png",
  "embeds": [{
    "title": {{encode (index .IDs "title")}},
    "timestamp": "{{timestamp .Time}}",
    "author": {
     "name": {{encode (print "Unpackerr: " .Title)}},
     "icon_url": "https://unpackerr.zip/img/icon.png",
     "url": "https://github.com/Unpackerr/unpackerr/releases"
    },
    "color": {{ if (eq 1 .Event)}}1752220
            {{- else if (eq 2 .Event)}}16384255
            {{- else if(eq 3 .Event)}}10038562
            {{- else if(eq 4 .Event)}}786176
            {{- else if(eq 5 .Event)}}12745742
            {{- else}}16711695{{end}},
    "fields": [
     {"name": "Path", "value": {{encode .Path}}, "inline": false},
     {"name": "App", "value": {{encode .App}}, "inline": true}{{ if .Data }}
     {{ if .Data.Archives}},{"name": "Archives", "value": "{{len .Data.Archives}}", "inline": true}
     {{end -}}
     {{ if .Data.Elapsed.Duration}},{"name": "Elapsed", "value": "{{.Data.Elapsed}}", "inline": true}
     {{end -}}
     {{ if .Data.Files}},{"name": "Files", "value": "{{len .Data.Files}}", "inline": true}
     {{end -}}
     {{ if .Data.Bytes}},{"name": "Size", "value": "{{humanbytes .Data.Bytes}}", "inline": true}
     {{end -}}
     {{ if and (gt .Event 1) (lt .Event 5)}},{"name": "Queue", "value": "{{.Data.Queue}}", "inline": true}
     {{end -}}
     {{ if .Data.Error }},{"name": "Error", "value": {{encode .Data.Error}}, "inline": false}
     {{end}}{{end -}}
    ],
    "footer": {
     "text": "v{{.Version}}-{{.Revision}} ({{.OS}}/{{.Arch}})",
     "icon_url": "https://docs.golift.io/integrations/golift.png"
    }
  }]
}
`

const WebhookTemplatePushover = `token={{formencode (token)}}&user={{formencode (channel)}}` +
	`&html=1&title={{formencode .Title}}&` +
	`{{if nickname}}device={{formencode (nickname)}}&{{end}}message=<pre><b>App</b>: {{formencode (htmlencode .App)}}
<b>Name</b>: {{formencode (htmlencode (index .IDs "title"))}}
<b>Path</b>: {{formencode (htmlencode .Path)}}
{{ if .Data -}}
{{ if .Data.Elapsed.Duration}}<b>Time</b>: {{.Data.Elapsed}}
{{end}}{{ if .Data.Archives}}<b>RARs</b>: {{len .Data.Archives}}
{{end}}{{ if .Data.Files}}<b>Files</b>: {{len .Data.Files}}
{{end}}{{ if .Data.Bytes}}<b>Bytes</b>: {{humanbytes .Data.Bytes}}
{{end}}{{ if and (gt .Event 1) (lt .Event 5)}}<b>Queue</b>: {{.Data.Queue}}
{{end}}{{ if .Data.Error}}
<font color="#FF0000"><b>ERROR</b>: {{formencode (htmlencode .Data.Error)}}</font>
{{end}}{{end -}}</pre>`

// WebhookTemplateSlack is a built-in template for sending a message to Slack.
const WebhookTemplateSlack = `
{
  "username": {{encode (nickname)}},
  {{if channel}}"channel": {{encode (channel)}},{{end}}
  "icon_url": "https://unpackerr.zip/img/icon.png",
  "blocks": [
    {
      "type": "header",
      "text": {
        "type": "plain_text",
        "text": {{encode (print "Unpackerr: " .Title)}}
      }
    },
    {
      "type": "section",
      "text": {
        "type": "mrkdwn",
        "text": {{encode (print ":star: *" (index .IDs "title") "*")}}
      }
    },
    {
      "type": "section",
      "text": {
        "type": "mrkdwn",
        "text": {{encode (print "*Path*: " .Path)}}
      }
    },
    {
      "type": "section",
      "fields": [
        {
          "type": "mrkdwn",
          "text": "*Version*\nv{{.Version}}-{{.Revision}}"
        },
        {
          "type": "mrkdwn",
          "text": "*OS (Go)*\n{{.OS}} ({{.Arch}}/{{.Go}})"
        },
        {
          "type": "mrkdwn",
          "text": {{encode (print "*App*\n" .App)}}
        }{{ if .Data }}
        {{ if .Data.Bytes }},{
          "type": "mrkdwn",
          "text": "*Size*\n{{humanbytes .Data.Bytes}}"
        }{{end -}}
        {{ if .Data.Archives }},{
          "type": "mrkdwn",
          "text": "*Archives*\n{{len .Data.Archives}}"
        }{{end -}}
        {{ if .Data.Files }},{
          "type": "mrkdwn",
          "text": "*Files*\n{{len .Data.Files}}"
        }{{end -}}
        {{ if and (gt .Event 1) (lt .Event 5)}},{
          "type": "mrkdwn",
          "text": "*Queue*\n{{.Data.Queue}}"
        }{{end -}}
        {{ if .Data.Elapsed.Duration }},{
          "type": "mrkdwn",
          "text": "*Elapsed*\n{{.Data.Elapsed}}"
        }{{end}}{{end -}}
      ]
    }{{if and .Data .Data.Error}},{
      "type": "section",
      "text": {
        "type": "mrkdwn",
        "text": {{encode (print "*Error*: " .Data.Error)}}
      }
    }{{end}}
  ]
}
`

// WebhookTemplateNtfy is the Markdown body posted to an ntfy topic URL.
// Title, priority, tags, and Markdown are request headers.
// Two spaces before each newline are a CommonMark hard break. A single
// newline is a soft break, and ntfy renders that as a space.
const WebhookTemplateNtfy = `**App**: {{.App}}  
**Name**: {{with index .IDs "title"}}{{.}}{{end}}  
**Path**: {{.Path}}{{ if .Data }}{{ if .Data.Elapsed.Duration }}  
**Elapsed**: {{.Data.Elapsed}}{{end -}}
{{ if .Data.Archives }}  
**Archives**: {{len .Data.Archives}}{{end -}}
{{ if .Data.Files }}  
**Files**: {{len .Data.Files}}{{end -}}
{{ if .Data.Bytes }}  
**Size**: {{humanbytes .Data.Bytes}}{{end -}}
{{ if and (gt .Event 1) (lt .Event 5) }}  
**Queue**: {{.Data.Queue}}{{end -}}
{{ if .Data.Error}}  
**ERROR**: {{.Data.Error}}{{end}}{{end}}
`

// WebhookTemplateApprise POSTs {title, body, type} at apprise-api /notify.
const WebhookTemplateApprise = `{
  "title": {{encode (print (or (nickname) "Unpackerr") ": " .Title)}},
  "body": "**App**: {{rawencode .App}}  \n` +
	`**Name**: {{rawencode (index .IDs "title")}}  \n**Path**: {{rawencode .Path -}}
    {{ if .Data }}{{ if .Data.Elapsed.Duration }}  \n**Elapsed**: {{.Data.Elapsed}}{{end -}}
    {{ if .Data.Archives }}  \n**Archives**: {{len .Data.Archives}}{{end -}}
    {{ if .Data.Files }}  \n**Files**: {{len .Data.Files}}{{end -}}
    {{ if .Data.Bytes }}  \n**Size**: {{humanbytes .Data.Bytes}}{{end -}}
    {{ if and (gt .Event 1) (lt .Event 5) }}  \n**Queue**: {{.Data.Queue}}{{end -}}
    {{ if .Data.Error}}  \n**ERROR**: {{rawencode .Data.Error}}{{end}}{{end}}",
  "type": {{ if or (eq 3 .Event) (eq 7 .Event) }}"failure"` +
	`{{ else if or (eq 4 .Event) (eq 5 .Event) (eq 8 .Event) }}"success"{{ else }}"info"{{ end }}
}
`

// WebhookTemplateMattermost is an incoming-webhook payload for homelab Mattermost.
const WebhookTemplateMattermost = `{
  "username": {{encode (nickname)}},
  {{if channel}}"channel": {{encode (channel)}},{{end}}
  "icon_url": "https://unpackerr.zip/img/icon.png",
  "text": "#### Unpackerr: {{rawencode .Title}}  \n` +
	`**{{rawencode (index .IDs "title")}}**  \n*App*: {{rawencode .App}}  \n*Path*: {{rawencode .Path -}}
    {{ if .Data }}{{ if .Data.Elapsed.Duration }}  \n*Elapsed*: {{.Data.Elapsed}}{{end -}}
    {{ if .Data.Archives }}  \n*Archives*: {{len .Data.Archives}}{{end -}}
    {{ if .Data.Files }}  \n*Files*: {{len .Data.Files}}{{end -}}
    {{ if .Data.Bytes }}  \n*Size*: {{humanbytes .Data.Bytes}}{{end -}}
    {{ if and (gt .Event 1) (lt .Event 5) }}  \n*Queue*: {{.Data.Queue}}{{end -}}
    {{ if .Data.Error}}  \n**Error**: {{rawencode .Data.Error}}{{end}}{{end}}"
}
`

// Template returns a template specific to this webhook.
//
//nolint:wrapcheck
func (w *Config) Template() (*template.Template, error) {
	tmpl := template.New("webhook").Funcs(w.templateFuncs())
	profile := Detect(w.TempName, w.URL, w.TmplPath)

	if profile.Name == ProfileCustom {
		body, err := os.ReadFile(w.TmplPath)
		if err != nil {
			return nil, fmt.Errorf("template file: %w", err)
		}

		return tmpl.Parse(string(body))
	}

	body, ok := BuiltinWebhookTemplate(profile.Name)
	if !ok {
		body = WebhookTemplateNotifiarr
	}

	return tmpl.Parse(body)
}

func (w *Config) templateFuncs() template.FuncMap {
	return template.FuncMap{
		"encode":     encodeJSON,
		"rawencode":  rawEncodeJSON,
		"formencode": func(v any) string { return url.QueryEscape(fmt.Sprint(v)) },
		"htmlencode": func(v any) string { return html.EscapeString(fmt.Sprint(v)) },
		"separator":  separator,
		"humanbytes": humanbytes,
		"nickname":   func() string { return w.Nickname },
		"channel":    func() string { return w.Channel },
		"token":      func() string { return w.Token },
		"timestamp":  func(t time.Time) string { return t.Format(time.RFC3339) },
		"name":       func() string { return w.Name },
	}
}

const (
	webhookTemplateFilePrefix = "unpackerr-webhook-"
	webhookTemplateFileExt    = ".tmpl"
)

// BuiltinWebhookTemplate returns a built-in webhook template body.
func BuiltinWebhookTemplate(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ProfileNotifiarr:
		return WebhookTemplateNotifiarr, true
	case ProfileDiscord:
		return WebhookTemplateDiscord, true
	case ProfileTelegram:
		return WebhookTemplateTelegram, true
	case ProfileSlack:
		return WebhookTemplateSlack, true
	case ProfilePushover:
		return WebhookTemplatePushover, true
	case ProfileGotify:
		return WebhookTemplateGotify, true
	case ProfileNtfy:
		return WebhookTemplateNtfy, true
	case ProfileApprise:
		return WebhookTemplateApprise, true
	case ProfileMattermost:
		return WebhookTemplateMattermost, true
	default:
		return "", false
	}
}

// WebhookTemplateFileName is the locked basename for a built-in template dump.
func WebhookTemplateFileName(name string) string {
	return webhookTemplateFilePrefix + strings.ToLower(strings.TrimSpace(name)) + webhookTemplateFileExt
}

func encodeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("json encode: %w", err)
	}

	return string(encoded), nil
}

func rawEncodeJSON(value any) (string, error) {
	encoded, err := encodeJSON(value)
	if err != nil {
		return "", err
	}

	if len(encoded) >= 2 && encoded[0] == '"' && encoded[len(encoded)-1] == '"' {
		return encoded[1 : len(encoded)-1], nil
	}

	return encoded, nil
}

func separator(separator string) func() string {
	var found bool

	return func() string {
		if !found {
			found = true
			return ""
		}

		return separator
	}
}

func humanbytes(size uint64) string {
	const byteUnit = 1024

	// This is from https://yourbasic.org/golang/formatting-byte-size-to-human-readable-format/
	// This func converts a size to a human readable byte string.
	if size < byteUnit {
		return fmt.Sprintf("%dB", size)
	}

	div, exp := uint64(byteUnit), 0

	for n := size / byteUnit; n >= byteUnit; n /= byteUnit {
		div *= byteUnit
		exp++
	}

	return fmt.Sprintf("%.1f%ciB", float64(size)/float64(div), "KMGTPE"[exp])
}
