package hooks

import (
	"errors"
	"net/url"
	"strings"
)

// redactedURL replaces a webhook URL that has no host worth showing.
const redactedURL = "<redacted url>"

// redactURL keeps only the scheme and host. Discord, Slack, Telegram and others
// put the token in the path; some services use the query or userinfo.
func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return redactedURL
	}

	return parsed.Scheme + "://" + parsed.Host + "/..."
}

// redactURLError strips the secret parts of the URL that net/http and net/url
// put in their errors. The error chain is kept, so errors.Is and As still work.
func redactURLError(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		urlErr.URL = redactURL(urlErr.URL)
	}

	return err
}

// LogName is the hook name for log lines. ValidateWebhooks names an unnamed
// webhook after its URL, so a name that is a URL is redacted.
func (w *Config) LogName() string {
	lower := strings.ToLower(w.Name)
	if w.Name != "" && w.Name == w.URL ||
		strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return redactURL(w.Name)
	}

	return w.Name
}
