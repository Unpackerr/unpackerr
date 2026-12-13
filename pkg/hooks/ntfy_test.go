package hooks

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Unpackerr/unpackerr/pkg/extract"
	"golift.io/cnfg"
)

func TestNtfyPublishHeaders(t *testing.T) {
	t.Parallel()

	failed := &Payload{Event: extract.DELETEFAILED, EventTitle: "Delete Failed"}
	hook := &Config{URL: "https://ntfy.sh/mytopic", Nickname: "Box\n1"}
	headers := ntfyPublishHeaders(hook, failed)

	if headers["Title"] != "Box 1: Delete Failed" || headers["Priority"] != "5" ||
		headers["Tags"] != "unpackerr,warning" || headers["Markdown"] != "yes" {
		t.Fatalf("%+v", headers)
	}

	ok := ntfyPublishHeaders(&Config{URL: "https://ntfy.home.lan/media"}, &Payload{Event: extract.EXTRACTED})
	if ok["Priority"] != "3" || ok["Tags"] != "unpackerr,white_check_mark" ||
		!strings.HasPrefix(ok["Title"], "Unpackerr: ") {
		t.Fatalf("%+v", ok)
	}

	custom := &Config{URL: "https://ntfy.sh/mytopic", TmplPath: "/tmp/custom.tmpl"}
	if ntfyPublishHeaders(custom, failed) != nil {
		t.Fatal("custom template should post its own body")
	}

	if ntfyPublishHeaders(nil, failed) != nil || ntfyPublishHeaders(hook, nil) != nil {
		t.Fatal("nil hook or payload")
	}
}

func TestNtfyContentTypeDefault(t *testing.T) {
	t.Parallel()

	hook := &Config{URL: "https://ntfy.sh/mytopic"}
	if err := ValidateWebhooks([]*Config{hook}, time.Second); err != nil {
		t.Fatal(err)
	}

	if hook.CType != "text/markdown" {
		t.Fatalf("CType %q", hook.CType)
	}

	kept := &Config{URL: "https://ntfy.sh/mytopic", CType: "text/plain"}
	if err := ValidateWebhooks([]*Config{kept}, time.Second); err != nil {
		t.Fatal(err)
	}

	if kept.CType != "text/plain" {
		t.Fatalf("explicit content type %q", kept.CType)
	}
}

func TestNtfyPostsMarkdownToTopicURL(t *testing.T) {
	t.Parallel()

	payload := SamplePayload()
	if err := PrepareSample(payload, extract.DELETEFAILED); err != nil {
		t.Fatal(err)
	}

	payload.App = "Sonarr"

	const wantBody = "**App**: Sonarr  \n" +
		"**Name**: Some Cool Title Name Here  \n" +
		"**Path**: /this/is/a/path  \n" +
		"**Archives**: 2  \n" +
		"**Files**: 2  \n" +
		"**ERROR**: unable to delete files\n"

	t.Run("fire", func(t *testing.T) {
		t.Parallel()
		assertNtfyTopicPost(t, wantBody, func(hook *Config) error {
			_, err := Fire(t.Context(), hook, payload)

			return err
		})
	})

	t.Run("worker", func(t *testing.T) {
		t.Parallel()
		assertNtfyTopicPost(t, wantBody, func(hook *Config) error {
			return SendWithLog(noopLogger{}, hook, payload)
		})
	})
}

func assertNtfyTopicPost(t *testing.T, wantBody string, send func(*Config) error) {
	t.Helper()

	var (
		gotPath string
		gotBody string
		header  http.Header
	)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		gotPath = request.URL.Path
		gotBody = string(body)
		header = request.Header.Clone()

		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	hook := &Config{
		Name:     "ntfy",
		URL:      server.URL + "/mytopic",
		TempName: ProfileNtfy,
		Token:    "secret",
		Nickname: "Box",
		CType:    "text/markdown",
		Timeout:  cnfg.Duration{Duration: 2 * time.Second},
		Headers:  map[string]string{"Title": "ignored", "X-Custom": "kept"},
		Silent:   true,
	}
	hook.ensureClient()

	if err := send(hook); err != nil {
		t.Fatal(err)
	}

	if gotPath != "/mytopic" {
		t.Fatalf("path %q", gotPath)
	}

	if gotBody != wantBody {
		t.Fatalf("body:\n%s", gotBody)
	}

	requireHeader(t, header, "Title", "Box: Delete Failed")
	requireHeader(t, header, "Priority", "5")
	requireHeader(t, header, "Tags", "unpackerr,warning")
	requireHeader(t, header, "Markdown", "yes")
	requireHeader(t, header, "Content-Type", "text/markdown")
	requireHeader(t, header, "Authorization", "Bearer secret")
	requireHeader(t, header, "X-Custom", "kept")
}

func requireHeader(t *testing.T, header http.Header, key, want string) {
	t.Helper()

	if header.Get(key) != want {
		t.Fatalf("%s %q", key, header.Get(key))
	}
}
