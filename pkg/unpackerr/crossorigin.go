package unpackerr

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

// withCrossOriginGuard rejects unsafe browser requests from another origin.
// Requests with neither Origin nor Sec-Fetch-Site still pass, so curl and
// API clients keep working. A request whose Origin matches ws_origins is
// accepted too, using the same case-insensitive path.Match rules as GET /ws.
func (u *Unpackerr) withCrossOriginGuard(next http.Handler) http.Handler {
	guard := http.NewCrossOriginProtection()

	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if err := guard.Check(request); err != nil && !u.originAllowedByWSPatterns(request.Header.Get("Origin")) {
			writeJSON(response, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}

		next.ServeHTTP(response, request)
	})
}

// originAllowedByWSPatterns reports whether origin matches a ws_origins entry.
// Matching follows the websocket library: case-insensitive path.Match, against
// the origin host, or against scheme://host when the pattern contains "://".
func (u *Unpackerr) originAllowedByWSPatterns(origin string) bool {
	if origin == "" {
		return false
	}

	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}

	for _, pattern := range u.wsOriginPatterns() {
		target := parsed.Host
		if strings.Contains(pattern, "://") {
			target = parsed.Scheme + "://" + parsed.Host
		}

		matched, matchErr := path.Match(strings.ToLower(pattern), strings.ToLower(target))
		if matchErr == nil && matched {
			return true
		}
	}

	return false
}
