package unpackerr

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	handler := withSecurityHeaders(unpack.Webserver.router)

	for _, target := range []string{"/", "/api/auth/me"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
			t.Fatalf("%s CSP %q", target, got)
		}

		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s nosniff %q", target, got)
		}

		if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
			t.Fatalf("%s referrer %q", target, got)
		}
	}
}
