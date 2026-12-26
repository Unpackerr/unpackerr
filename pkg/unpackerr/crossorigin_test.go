package unpackerr

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func noauthHandler(t *testing.T) (*Unpackerr, http.Handler) {
	t.Helper()

	unpack := testAuthUnpackerr(t)
	unpack.Webserver.UIPassword = authNone
	unpack.Webserver.allow = MakeIPs([]string{"192.0.2.1/32"})

	return unpack, unpack.webHandler()
}

func postCrossOrigin(
	t *testing.T, handler http.Handler, target, body string, setup func(*http.Request),
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.1:9999"
	req.Host = "unpackerr.example:5656"

	if setup != nil {
		setup(req)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func TestCrossOriginGuard(t *testing.T) {
	t.Parallel()

	_, handler := noauthHandler(t)
	marker := filepath.Join(t.TempDir(), "ran")
	body := `{"command":"/usr/bin/touch ` + marker + `"}`

	cross := postCrossOrigin(t, handler, "/api/config/cmdhooks/test", body, func(req *http.Request) {
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if cross.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d %s", cross.Code, cross.Body.String())
	}

	if _, err := os.Stat(marker); err == nil {
		t.Fatal("cross-site POST ran the command")
	}

	sameSite := postCrossOrigin(t, handler, "/api/config/cmdhooks/test", body, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://unpackerr.example:3000")
		req.Header.Set("Sec-Fetch-Site", "same-site")
	})
	if sameSite.Code != http.StatusForbidden {
		t.Fatalf("same-site other port: %d %s", sameSite.Code, sameSite.Body.String())
	}

	sameOrigin := postCrossOrigin(t, handler, "/api/config/cmdhooks/test", body, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://unpackerr.example:5656")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	})
	if sameOrigin.Code != http.StatusOK {
		t.Fatalf("same-origin POST: %d %s", sameOrigin.Code, sameOrigin.Body.String())
	}

	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("same-origin POST did not run the command: %v", err)
	}

	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	bare := postCrossOrigin(t, handler, "/api/config/cmdhooks/test", body, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
	})
	if bare.Code != http.StatusOK {
		t.Fatalf("POST without Origin: %d %s", bare.Code, bare.Body.String())
	}
}

func TestCrossOriginGuardTrustedOriginAndLogin(t *testing.T) {
	t.Parallel()

	unpack, handler := noauthHandler(t)
	unpack.Webserver.WSOrigins = []string{"https://ui.example.com", "localhost:5173"}

	trusted := postCrossOrigin(t, handler, "/api/auth/login", `{}`, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://ui.example.com")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if trusted.Code == http.StatusForbidden && strings.Contains(trusted.Body.String(), "cross-origin") {
		t.Fatalf("trusted origin rejected: %d %s", trusted.Code, trusted.Body.String())
	}

	hostOnly := postCrossOrigin(t, handler, "/api/auth/login", `{}`, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:5173")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if hostOnly.Code == http.StatusForbidden && strings.Contains(hostOnly.Body.String(), "cross-origin") {
		t.Fatalf("host-only trust entry rejected: %d %s", hostOnly.Code, hostOnly.Body.String())
	}

	login := postCrossOrigin(t, handler, "/api/auth/login", `{"name":"admin","kdf":"00"}`, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if login.Code != http.StatusForbidden || !strings.Contains(login.Body.String(), "cross-origin") {
		t.Fatalf("cross-site login: %d %s", login.Code, login.Body.String())
	}

	get := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/auth/me", nil)
	get.RemoteAddr = "192.0.2.1:9999"
	get.Host = "unpackerr.example:5656"
	get.Header.Set("Origin", "http://evil.example")
	get.Header.Set("Sec-Fetch-Site", "cross-site")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, get)

	if rec.Code != http.StatusOK {
		t.Fatalf("cross-site GET: %d %s", rec.Code, rec.Body.String())
	}
}
