package unpackerr

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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

func postLogin(t *testing.T, handler http.Handler, setup func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/auth/login", strings.NewReader(`{}`))
	req.RemoteAddr = "192.0.2.1:9999"
	req.Host = "unpackerr.example:5656"
	req.Header.Set("Content-Type", "application/json")

	if setup != nil {
		setup(req)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func crossOriginRejected(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "cross-origin")
}

func TestCrossOriginGuard(t *testing.T) {
	t.Parallel()

	_, handler := noauthHandler(t)

	cross := postLogin(t, handler, func(req *http.Request) {
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if !crossOriginRejected(cross) {
		t.Fatalf("cross-site POST: %d %s", cross.Code, cross.Body.String())
	}

	sameSite := postLogin(t, handler, func(req *http.Request) {
		req.Header.Set("Origin", "http://unpackerr.example:3000")
		req.Header.Set("Sec-Fetch-Site", "same-site")
	})
	if !crossOriginRejected(sameSite) {
		t.Fatalf("same-site other port: %d %s", sameSite.Code, sameSite.Body.String())
	}

	sameOrigin := postLogin(t, handler, func(req *http.Request) {
		req.Header.Set("Origin", "http://unpackerr.example:5656")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	})
	if crossOriginRejected(sameOrigin) {
		t.Fatalf("same-origin POST rejected: %d %s", sameOrigin.Code, sameOrigin.Body.String())
	}

	bare := postLogin(t, handler, nil)
	if crossOriginRejected(bare) {
		t.Fatalf("POST without Origin rejected: %d %s", bare.Code, bare.Body.String())
	}
}

func TestCrossOriginGuardTrustedOrigins(t *testing.T) {
	t.Parallel()

	unpack, handler := noauthHandler(t)
	unpack.Webserver.WSOrigins = []string{
		"https://ui.example.com",
		"localhost:5173",
		"*.trusted.example",
		"HTTPS://CASE.EXAMPLE.COM",
	}

	cases := []struct {
		name   string
		origin string
		reject bool
	}{
		{name: "exact", origin: "https://ui.example.com"},
		{name: "host only", origin: "http://localhost:5173"},
		{name: "wildcard", origin: "https://ui.trusted.example"},
		{name: "uppercase", origin: "https://case.example.com"},
		{name: "other", origin: "https://evil.example", reject: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			rec := postLogin(t, handler, func(req *http.Request) {
				req.Header.Set("Origin", testCase.origin)
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			})
			if crossOriginRejected(rec) != testCase.reject {
				t.Fatalf("%s: %d %s", testCase.origin, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCrossOriginGuardLoginAndGET(t *testing.T) {
	t.Parallel()

	_, handler := noauthHandler(t)

	login := postLogin(t, handler, func(req *http.Request) {
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if !crossOriginRejected(login) {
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

func TestCrossOriginGuardLogsRejection(t *testing.T) {
	t.Parallel()

	unpack, _ := noauthHandler(t)

	var logged bytes.Buffer

	unpack.HTTP.SetOutput(&logged)
	handler := unpack.webHandler()

	rec := postLogin(t, handler, func(req *http.Request) {
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if !crossOriginRejected(rec) {
		t.Fatalf("cross-site POST: %d %s", rec.Code, rec.Body.String())
	}

	if !strings.Contains(logged.String(), " 403 ") {
		t.Fatalf("access log missing 403: %q", logged.String())
	}
}
