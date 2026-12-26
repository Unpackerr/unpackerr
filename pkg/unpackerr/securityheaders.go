package unpackerr

import "net/http"

// contentSecurityPolicy is the browser policy for the embedded UI.
// script-src 'self' blocks inline event handlers. style-src allows inline
// styles because Bootstrap and the UI set element styles. frame-ancestors is
// omitted so a homepage dashboard can still iframe the UI.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self' data:; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'"

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		header := response.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(response, request)
	})
}
