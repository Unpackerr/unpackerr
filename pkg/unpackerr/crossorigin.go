package unpackerr

import (
	"net/http"
	"strings"
)

// withCrossOriginGuard rejects unsafe browser requests from another origin.
// Requests with neither Origin nor Sec-Fetch-Site still pass, so curl and
// API clients keep working. Trust-page ws_origins are accepted as well.
func (u *Unpackerr) withCrossOriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if err := u.crossOriginProtection().Check(request); err != nil {
			writeJSON(response, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}

		next.ServeHTTP(response, request)
	})
}

func (u *Unpackerr) crossOriginProtection() *http.CrossOriginProtection {
	guard := http.NewCrossOriginProtection()

	for _, origin := range u.trustedCrossOrigins() {
		_ = guard.AddTrustedOrigin(origin)
	}

	return guard
}

// trustedCrossOrigins turns ws_origins entries into Origin values.
// A host pattern such as localhost:5173 becomes both http and https.
func (u *Unpackerr) trustedCrossOrigins() []string {
	patterns := u.wsOriginPatterns()
	if len(patterns) == 0 {
		return nil
	}

	out := make([]string, 0, len(patterns)+len(patterns))

	for _, pattern := range patterns {
		if pattern == "*" || strings.ContainsAny(pattern, "*?") {
			continue
		}

		if strings.Contains(pattern, "://") {
			out = append(out, strings.TrimRight(pattern, "/"))
			continue
		}

		out = append(out, "http://"+pattern, "https://"+pattern)
	}

	return out
}
