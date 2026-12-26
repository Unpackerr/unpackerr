package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Unpackerr/unpackerr/pkg/extract"
	"golift.io/starr"
)

func TestNotifiarrTemplateCustomIDs(t *testing.T) {
	t.Parallel()

	payload := &Payload{
		Path:       "/dl",
		App:        starr.Sonarr,
		IDs:        map[string]any{"title": "Show"},
		CustomIDs:  map[string]string{"url": "https://unpackerr.example"},
		Event:      extract.EXTRACTED,
		Retries:    3,
		EventTitle: "Archive Found",
		Time:       time.Unix(0, 0).UTC(),
	}

	body := renderHookTemplate(t, "notifiarr", payload)

	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("json: %v\n%s", err, body)
	}

	ids, _ := parsed["ids"].(map[string]any)
	if ids["title"] != "Show" {
		t.Fatalf("ids %+v", ids)
	}

	if _, ok := ids["url"]; ok {
		t.Fatalf("custom id merged into ids: %+v", ids)
	}

	custom, _ := parsed["customIDs"].(map[string]any)
	if custom["url"] != "https://unpackerr.example" {
		t.Fatalf("customIDs %+v body=%s", custom, body)
	}

	if parsed["retries"] != float64(3) {
		t.Fatalf("retries %+v", parsed["retries"])
	}

	if parsed["eventTitle"] != "Archive Found" {
		t.Fatalf("eventTitle %+v", parsed["eventTitle"])
	}
}

func TestBuiltinTemplatesEncodeApp(t *testing.T) {
	t.Parallel()

	const app = "Sports & News+"

	payload := &Payload{
		Path:  "/dl/show",
		App:   starr.App(app),
		IDs:   map[string]any{"title": "Episode"},
		Event: extract.EXTRACTED,
		Time:  time.Unix(0, 0).UTC(),
		Data:  &XtractPayload{},
	}

	for _, name := range []string{
		"notifiarr", "discord", "telegram", "slack", "pushover", "gotify",
		"ntfy", "apprise", "mattermost",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := renderHookTemplate(t, name, payload)

			switch name {
			case "pushover":
				assertPushoverApp(t, body, app)
			case "ntfy":
				if !strings.Contains(body, app) {
					t.Fatalf("ntfy missing app:\n%s", body)
				}
			case "telegram":
				var parsed struct {
					Text string `json:"text"`
				}
				if err := json.Unmarshal([]byte(body), &parsed); err != nil {
					t.Fatalf("telegram json: %v\n%s", err, body)
				}

				if strings.Contains(parsed.Text, app) {
					t.Fatalf("telegram HTML left %q unescaped", app)
				}

				if !strings.Contains(parsed.Text, "Sports &amp; News+") {
					t.Fatalf("telegram missing html-escaped app:\n%s", parsed.Text)
				}
			default:
				assertJSONApp(t, name, body, app)
			}
		})
	}
}

func TestBuiltinWebhookTemplateNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"notifiarr", "discord", "telegram", "slack", "pushover", "gotify",
		"ntfy", "apprise", "mattermost",
	} {
		body, ok := BuiltinWebhookTemplate(name)
		if !ok || body == "" {
			t.Fatalf("%s missing", name)
		}
	}

	if _, ok := BuiltinWebhookTemplate("nope"); ok {
		t.Fatal("unknown template should be missing")
	}

	if got := WebhookTemplateFileName("Discord"); got != "unpackerr-webhook-discord.tmpl" {
		t.Fatalf("file name %q", got)
	}
}

func TestTemplatePathBeatsNotifiarrURL(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "custom.tmpl")
	if err := os.WriteFile(path, []byte("from-file"), 0o600); err != nil {
		t.Fatal(err)
	}

	tmpl, err := (&Config{
		URL:      "https://notifiarr.com/api/v1/notification/unpackerr",
		TmplPath: path,
	}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, &Payload{}); err != nil {
		t.Fatal(err)
	}

	if buf.String() != "from-file" {
		t.Fatalf("got %q", buf.String())
	}
}

func TestNamedTemplateBeatsTemplatePath(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "custom.tmpl")
	if err := os.WriteFile(path, []byte("from-file"), 0o600); err != nil {
		t.Fatal(err)
	}

	tmpl, err := (&Config{
		TempName: "discord",
		URL:      "https://notifiarr.com/api/v1/notification/unpackerr",
		TmplPath: path,
	}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, &Payload{Path: "/dl", App: "Sonarr"}); err != nil {
		t.Fatal(err)
	}

	if buf.String() == "from-file" {
		t.Fatal("named template should ignore template file")
	}

	if !strings.Contains(buf.String(), `"username"`) {
		t.Fatalf("expected discord template:\n%s", buf.String())
	}
}

func TestEncodeRejectsUnmarshalableValue(t *testing.T) {
	t.Parallel()

	tmpl, err := (&Config{TempName: "notifiarr"}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	err = tmpl.Execute(&buf, &Payload{
		IDs: map[string]any{"bad": make(chan int)},
	})
	if err == nil {
		t.Fatal("expected encode to fail on an unmarshalable value")
	}
}

func renderHookTemplate(t *testing.T, name string, payload *Payload) string {
	t.Helper()

	tmpl, err := (&Config{
		TempName: name,
		Nickname: "bot",
		Token:    "tok",
		Channel:  "chan",
	}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, payload); err != nil {
		t.Fatal(err)
	}

	return buf.String()
}

func TestBuiltinTemplatesEncodeEventTitle(t *testing.T) {
	t.Parallel()

	const title = `Done "now" & <gone>`

	payload := &Payload{
		Path:       "/dl",
		App:        "Sonarr",
		IDs:        map[string]any{"title": "Show"},
		Event:      extract.EXTRACTED,
		EventTitle: title,
		Time:       time.Unix(0, 0).UTC(),
		Data:       &XtractPayload{},
	}

	for _, name := range []string{"notifiarr", "discord", "telegram", "slack", "gotify", "ntfy", "apprise", "mattermost"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := renderHookTemplate(t, name, payload)
			if name == "ntfy" {
				headers := ntfyPublishHeaders(&Config{TempName: name, Nickname: "bot"}, payload)
				if strings.Contains(body, title) || !strings.Contains(headers["Title"], `Done "now"`) ||
					!strings.Contains(headers["Title"], "<gone>") {
					t.Fatalf("title header %q body:\n%s", headers["Title"], body)
				}

				return
			}

			var parsed any
			if err := json.Unmarshal([]byte(body), &parsed); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, body)
			}

			if name != "telegram" {
				if !strings.Contains(fmt.Sprint(parsed), `Done "now"`) {
					t.Fatalf("missing title:\n%s", body)
				}

				return
			}

			text, _ := parsed.(map[string]any)["text"].(string)
			if strings.Contains(text, "<gone>") {
				t.Fatalf("telegram HTML left raw: %q", text)
			}

			if !strings.Contains(text, "&lt;gone&gt;") {
				t.Fatalf("telegram missing escaped title: %q", text)
			}
		})
	}
}

func TestBuiltinTemplatesEmptyEventTitleFallsBack(t *testing.T) {
	t.Parallel()

	want := extract.EXTRACTED.Desc()
	payload := &Payload{
		Path:  "/dl",
		App:   "Sonarr",
		IDs:   map[string]any{"title": "Show"},
		Event: extract.EXTRACTED,
		Time:  time.Unix(0, 0).UTC(),
		Data:  &XtractPayload{},
	}

	if payload.Title() != want {
		t.Fatalf("Title() %q", payload.Title())
	}

	for _, name := range []string{
		"notifiarr", "discord", "telegram", "slack", "gotify", "pushover",
		"ntfy", "apprise", "mattermost",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := renderHookTemplate(t, name, payload)
			if name == "pushover" {
				if !strings.Contains(body, url.QueryEscape(want)) {
					t.Fatalf("pushover missing fallback %q:\n%s", want, body)
				}

				return
			}

			if name == "ntfy" {
				headers := ntfyPublishHeaders(&Config{TempName: name}, payload)
				if !strings.Contains(headers["Title"], want) {
					t.Fatalf("title header %q", headers["Title"])
				}

				return
			}

			if !strings.Contains(body, want) {
				t.Fatalf("missing fallback %q:\n%s", want, body)
			}
		})
	}
}

func TestBuiltinTemplatesRenderDataBytes(t *testing.T) {
	t.Parallel()

	const size uint64 = 2048

	payload := &Payload{
		Path:  "/dl",
		App:   "Sonarr",
		IDs:   map[string]any{"title": "Show"},
		Event: extract.EXTRACTED,
		Time:  time.Unix(0, 0).UTC(),
		Data:  &XtractPayload{Bytes: size},
	}

	want := humanbytes(size)

	for _, name := range []string{
		"notifiarr", "discord", "telegram", "slack", "gotify", "pushover",
		"ntfy", "apprise", "mattermost",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := renderHookTemplate(t, name, payload)
			if name == "notifiarr" {
				if !strings.Contains(body, "2048") {
					t.Fatalf("missing bytes:\n%s", body)
				}

				return
			}

			if !strings.Contains(body, want) {
				t.Fatalf("missing %q:\n%s", want, body)
			}
		})
	}
}

func assertPushoverApp(t *testing.T, body, app string) {
	t.Helper()

	values, err := url.ParseQuery(body)
	if err != nil {
		t.Fatal(err)
	}

	msg := values.Get("message")
	if msg == "" {
		t.Fatalf("pushover message empty; keys=%v body=%q", values, body)
	}

	if strings.Contains(msg, app) {
		t.Fatalf("pushover HTML left %q unescaped: %q", app, msg)
	}

	if !strings.Contains(msg, "Sports &amp; News+") {
		t.Fatalf("pushover missing html-escaped app: %q", msg)
	}
}

func assertJSONApp(t *testing.T, name, body, app string) {
	t.Helper()

	var parsed any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("%s invalid json: %v\n%s", name, err, body)
	}

	if !strings.Contains(fmt.Sprint(parsed), app) {
		t.Fatalf("%s missing app %q:\n%s", name, app, body)
	}
}

func TestNtfyAndAppriseMapFailedEvents(t *testing.T) {
	t.Parallel()

	payload := &Payload{
		Path:  "/dl",
		App:   "Sonarr",
		IDs:   map[string]any{"title": "Show"},
		Event: extract.EXTRACTFAILED,
		Time:  time.Unix(0, 0).UTC(),
		Data:  &XtractPayload{Error: "boom"},
	}

	ntfy := renderHookTemplate(t, ProfileNtfy, payload)
	headers := ntfyPublishHeaders(&Config{TempName: ProfileNtfy}, payload)

	if headers["Priority"] != "5" || headers["Tags"] != "unpackerr,warning" || !strings.Contains(ntfy, "**ERROR**: boom") {
		t.Fatalf("ntfy headers %+v body:\n%s", headers, ntfy)
	}

	apprise := renderHookTemplate(t, ProfileApprise, payload)

	var appriseJSON map[string]any
	if err := json.Unmarshal([]byte(apprise), &appriseJSON); err != nil {
		t.Fatalf("apprise json: %v\n%s", err, apprise)
	}

	if appriseJSON["type"] != "failure" {
		t.Fatalf("apprise type %+v", appriseJSON["type"])
	}

	okPayload := *payload
	okPayload.Event = extract.EXTRACTED
	okPayload.Data = &XtractPayload{}

	okApprise := renderHookTemplate(t, ProfileApprise, &okPayload)

	var okJSON map[string]any
	if err := json.Unmarshal([]byte(okApprise), &okJSON); err != nil {
		t.Fatal(err)
	}

	if okJSON["type"] != "success" {
		t.Fatalf("extracted type %+v", okJSON["type"])
	}
}

func TestTemplateSniffsNtfyAndMattermostURLs(t *testing.T) {
	t.Parallel()

	ntfy, err := (&Config{URL: "https://ntfy.sh/unpackerr"}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := ntfy.Execute(&buf, &Payload{Event: extract.QUEUED, IDs: map[string]any{}}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), "**App**:") {
		t.Fatalf("ntfy template:\n%s", buf.String())
	}

	mattermost, err := (&Config{URL: "https://chat.home.lan/hooks/abc", Nickname: "Unpackerr"}).Template()
	if err != nil {
		t.Fatal(err)
	}

	buf.Reset()

	if err := mattermost.Execute(&buf, &Payload{Event: extract.QUEUED, IDs: map[string]any{"title": "Show"}}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), `"username"`) {
		t.Fatalf("mattermost template:\n%s", buf.String())
	}
}

func TestMattermostEncodesNicknameAndChannel(t *testing.T) {
	t.Parallel()

	tmpl, err := (&Config{
		URL:      "https://chat.home.lan/hooks/abc",
		Nickname: `Unpackerr "bot"`,
		Channel:  `town-square`,
	}).Template()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, &Payload{Event: extract.QUEUED, IDs: map[string]any{"title": "Show"}}); err != nil {
		t.Fatal(err)
	}

	var payload map[string]any
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, buf.String())
	}

	if payload["username"] != `Unpackerr "bot"` || payload["channel"] != "town-square" {
		t.Fatalf("%+v", payload)
	}
}

func TestBuiltinTemplatesEncodeHostileValues(t *testing.T) {
	t.Parallel()

	hostile := "a\"b\\c\n</b>&\""
	payload := &Payload{
		Path:  "/dl/" + hostile,
		App:   "Sonarr",
		IDs:   map[string]any{"title": hostile, `id"key`: "v"},
		Event: extract.EXTRACTED,
		Time:  time.Unix(0, 0).UTC(),
		Data: &XtractPayload{
			Error:    hostile,
			Archives: []string{"arch" + hostile},
			Files:    []string{`file", "unpackerr_eventtype": "forged`},
		},
	}

	for _, name := range []string{
		"notifiarr", "discord", "telegram", "slack", "pushover", "gotify", "apprise", "mattermost",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertHostileTemplate(t, name, payload)
		})
	}

	assertNotifiarrHostileJSON(t, renderHookTemplate(t, "notifiarr", payload), payload)
}

func assertNotifiarrHostileJSON(t *testing.T, body string, payload *Payload) {
	t.Helper()

	var parsed struct {
		Event string `json:"unpackerr_eventtype"`
		Data  struct {
			Files []string `json:"files"`
		} `json:"data"`
		IDs map[string]any `json:"ids"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatal(err)
	}

	if parsed.Event == "forged" {
		t.Fatalf("event type was overwritten:\n%s", body)
	}

	if len(parsed.Data.Files) != 1 || parsed.Data.Files[0] != payload.Data.Files[0] {
		t.Fatalf("files %+v", parsed.Data.Files)
	}

	if parsed.IDs[`id"key`] != "v" {
		t.Fatalf("ids %+v", parsed.IDs)
	}
}

func assertHostileTemplate(t *testing.T, name string, payload *Payload) {
	t.Helper()

	body := renderHookTemplate(t, name, payload)
	if name == "pushover" {
		values, err := url.ParseQuery(body)
		if err != nil {
			t.Fatal(err)
		}

		if values.Get("token") != "tok" || values.Get("user") != "chan" || values.Get("device") != "bot" {
			t.Fatalf("pushover fields %v", values)
		}

		assertEscapedHostile(t, name, values.Get("message"), payload)

		return
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("%s invalid json: %v\n%s", name, err, body)
	}

	if name == "telegram" {
		text, _ := parsed["text"].(string)
		assertEscapedHostile(t, name, text, payload)
	}
}

func assertEscapedHostile(t *testing.T, name, text string, payload *Payload) {
	t.Helper()

	title, _ := payload.IDs["title"].(string)
	for _, raw := range []string{payload.Path, payload.Data.Error, title} {
		if strings.Contains(text, raw) {
			t.Fatalf("%s left hostile value unescaped: %q", name, text)
		}
	}

	if !strings.Contains(text, "&lt;/b&gt;") || !strings.Contains(text, "&amp;") {
		t.Fatalf("%s missing html-escaped hostile values: %q", name, text)
	}
}

func TestRawEncodeKeepsTrailingQuote(t *testing.T) {
	t.Parallel()

	got, err := rawEncodeJSON(`ends"`)
	if err != nil {
		t.Fatal(err)
	}

	if got != `ends\"` {
		t.Fatalf("rawencode %q", got)
	}
}
