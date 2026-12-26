package unpackerr

import (
	"net/http"
	"strings"
)

// contentSecurityPolicy is the browser policy for the embedded UI.
// script-src 'self' blocks inline event handlers. style-src allows inline
// styles because Bootstrap and the UI set element styles. frame-ancestors is
// omitted so a homepage dashboard can still iframe the UI.
// connect-src names the request host with ws and wss because some browsers,
// including Safari before 16, do not treat a WebSocket as 'self'.
func contentSecurityPolicy(host string) string {
	connect := "connect-src 'self'"
	if src := websocketConnectSrc(host); src != "" {
		connect += " " + src
	}

	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self' data:; " + connect + "; " +
		"object-src 'none'; base-uri 'self'; form-action 'self'"
}

// websocketConnectSrc returns same-host WebSocket sources for host.
// An empty or unsafe host adds nothing, so a bad Host header cannot extend the policy.
func websocketConnectSrc(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, " \t\r\n;,\"'") {
		return ""
	}

	return "ws://" + host + " wss://" + host
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		header := response.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy(request.Host))
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(response, request)
	})
}
