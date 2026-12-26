package unpackerr

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	handler := withSecurityHeaders(unpack.Webserver.router)

	for _, target := range []string{"/", "/api/auth/me"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req.Host = "unpackerr.example:5656"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		want := contentSecurityPolicy(req.Host)
		if got := rec.Header().Get("Content-Security-Policy"); got != want {
			t.Fatalf("%s CSP %q", target, got)
		}

		if !strings.Contains(want, "ws://unpackerr.example:5656") ||
			!strings.Contains(want, "wss://unpackerr.example:5656") {
			t.Fatalf("CSP missing websocket sources: %q", want)
		}

		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s nosniff %q", target, got)
		}

		if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
			t.Fatalf("%s referrer %q", target, got)
		}
	}
}

func TestWebsocketConnectSrcRejectsUnsafeHost(t *testing.T) {
	t.Parallel()

	if got := websocketConnectSrc("unpackerr.example:5656; script-src *"); got != "" {
		t.Fatalf("unsafe host produced %q", got)
	}

	if got := websocketConnectSrc(""); got != "" {
		t.Fatalf("empty host produced %q", got)
	}
}
