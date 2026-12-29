package hooks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Unpackerr/unpackerr/pkg/extract"
)

const testURLSecret = "SECRET-TOKEN"

type captureLogger struct {
	mutex sync.Mutex
	lines []string
}

func (c *captureLogger) add(msg string, v ...any) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.lines = append(c.lines, fmt.Sprintf(msg, v...))
}

func (c *captureLogger) Printf(msg string, v ...any) { c.add(msg, v...) }
func (c *captureLogger) Errorf(msg string, v ...any) { c.add(msg, v...) }
func (c *captureLogger) Debugf(msg string, v ...any) { c.add(msg, v...) }

func (c *captureLogger) String() string {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	return strings.Join(c.lines, "\n")
}

func TestRedactURL(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"https://discord.com/api/webhooks/1/" + testURLSecret:    "https://discord.com/...",
		"https://user:" + testURLSecret + "@host:8080/x?token=x": "https://host:8080/...",
		"https://host?token=" + testURLSecret:                    "https://host/...",
		"discord.com/api/webhooks/1/" + testURLSecret:            redactedURL,
		"https://host/%zz" + testURLSecret:                       redactedURL,
		"":                                                       redactedURL,
	} {
		if got := redactURL(raw); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestLogName(t *testing.T) {
	t.Parallel()

	secretURL := "https://discord.com/api/webhooks/1/" + testURLSecret

	for _, test := range []struct{ name, url, want string }{
		{"my hook", secretURL, "my hook"},
		{secretURL, secretURL, "https://discord.com/..."},
		{secretURL, "https://discord.com/api/webhooks/2/new", "https://discord.com/..."},
		{"host/" + testURLSecret, "host/" + testURLSecret, redactedURL},
		{"", "", ""},
	} {
		hook := &Config{Name: test.name, URL: test.url}
		if got := hook.LogName(); got != test.want {
			t.Errorf("LogName(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

// An unnamed webhook is named after its URL, so this covers the name and the error.
func TestWebhookLogsHideURLSecret(t *testing.T) {
	t.Parallel()

	good := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(good.Close)

	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()

	payload := &Payload{Path: "/dl", Event: extract.QUEUED, IDs: map[string]any{"title": "Show"}}

	for _, test := range []struct {
		name, base, template string
		save                 func(string)
		fail                 bool
	}{
		{"create", dead.URL, ProfileDiscord, nil, true},
		{"discord update", dead.URL, ProfileDiscord, func(string) {}, true},
		{"telegram update", dead.URL, ProfileTelegram, func(string) {}, true},
		{"success", good.URL, ProfileDiscord, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			hook := &Config{URL: test.base + "/bot" + testURLSecret + "/sendMessage", TempName: test.template}
			if err := ValidateWebhooks([]*Config{hook}, time.Second); err != nil {
				t.Fatal(err)
			}

			log := &captureLogger{}
			err := deliverWebhook(log, hook, payload, "", test.save)

			if (err != nil) != test.fail {
				t.Fatalf("deliver error %v, want failure %v", err, test.fail)
			}

			var urlErr *url.Error
			if test.fail && !errors.As(err, &urlErr) {
				t.Fatalf("error chain lost: %v", err)
			}

			if out := log.String(); strings.Contains(out, testURLSecret) || !strings.Contains(out, test.base+"/...") {
				t.Fatalf("log must show the host and hide the token:\n%s", out)
			}
		})
	}
}

func TestFireInvalidURLHidesSecret(t *testing.T) {
	t.Parallel()

	hook := &Config{URL: "https://host:bad/" + testURLSecret, TempName: ProfileDiscord}
	payload := &Payload{Path: "/dl", Event: extract.QUEUED}

	_, err := Fire(context.Background(), hook, payload)
	if err == nil || strings.Contains(err.Error(), testURLSecret) {
		t.Fatalf("want an error without the token, got %v", err)
	}
}

// net/http quotes a Location header it cannot parse in the cause, not in url.Error.URL.
func TestMalformedRedirectHidesSecret(t *testing.T) {
	t.Parallel()

	for _, location := range []string{
		"/webhooks/" + testURLSecret + "/%zz",
		testURLSecret + "%zz",
		`/a"b/` + testURLSecret + "/%zz",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Location", location)
			writer.WriteHeader(http.StatusTemporaryRedirect)
		}))
		t.Cleanup(srv.Close)

		payload := &Payload{Path: "/dl", Event: extract.QUEUED, IDs: map[string]any{"title": "Show"}}

		for _, save := range []func(string){nil, func(string) {}} {
			log := &captureLogger{}
			hook := updatingHook(t, srv.URL, ProfileDiscord)

			err := deliverWebhook(log, hook, payload, "", save)
			if err == nil || !strings.Contains(err.Error(), "Location header") {
				t.Fatalf("want a Location header error, got %v", err)
			}

			if out := log.String() + err.Error(); strings.Contains(out, testURLSecret) {
				t.Fatalf("token leaked for %q:\n%s", location, out)
			}

			if _, ok := errors.AsType[*url.Error](err); !ok {
				t.Fatalf("error chain lost: %v", err)
			}
		}
	}
}
