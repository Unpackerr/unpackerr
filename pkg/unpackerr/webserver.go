package unpackerr

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Unpackerr/unpackerr/frontend"
	"github.com/gorilla/securecookie"
	apachelog "github.com/lestrrat-go/apache-logformat/v2"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var errURLBaseBraces = errors.New("urlbase must not contain { or }")

type WebServer struct {
	Metrics      bool            `json:"metrics"      toml:"metrics"        xml:"metrics"        yaml:"metrics"`
	Pprof        bool            `json:"pprof"        toml:"pprof"          xml:"pprof"          yaml:"pprof"`
	LogFiles     int             `json:"logFiles"     toml:"log_files"      xml:"log_files"      yaml:"logFiles"`
	LogFileMb    int             `json:"logFileMb"    toml:"log_file_mb"    xml:"log_file_mb"    yaml:"logFileMb"`
	ListenAddr   string          `json:"listenAddr"   toml:"listen_addr"    xml:"listen_addr"    yaml:"listenAddr"`
	LogFile      string          `json:"logFile"      toml:"log_file"       xml:"log_file"       yaml:"logFile"`
	SSLCrtFile   string          `json:"sslCertFile"  toml:"ssl_cert_file"  xml:"ssl_cert_file"  yaml:"sslCertFile"`
	SSLKeyFile   string          `json:"sslKeyFile"   toml:"ssl_key_file"   xml:"ssl_key_file"   yaml:"sslKeyFile"`
	URLBase      string          `json:"urlbase"      toml:"urlbase"        xml:"urlbase"        yaml:"urlbase"`
	Upstreams    StringSlice     `json:"upstreams"    toml:"upstreams"      xml:"upstreams"      yaml:"upstreams"`
	WSOrigins    StringSlice     `json:"wsOrigins"    toml:"ws_origins"     xml:"ws_origins"     yaml:"wsOrigins"`
	UIPassword   CryptPass       `json:"uiPassword"   toml:"ui_password"    xml:"ui_password"    yaml:"uiPassword"`
	UIRoleHeader string          `json:"uiRoleHeader" toml:"ui_role_header" xml:"ui_role_header" yaml:"uiRoleHeader"`
	APIKeys      []APIKey        `json:"apiKeys"      toml:"api_keys"       xml:"api_keys"       yaml:"apiKeys"`
	Roles        map[string]Role `json:"roles"        toml:"roles"          xml:"roles"          yaml:"roles"`
	allow        AllowedIPs
	router       *http.ServeMux
	server       *http.Server
	keyPerms     map[string][]string
	cookies      *securecookie.SecureCookie
	failDelay    time.Duration
}

func (w *WebServer) listenAddr() string {
	if w == nil {
		return ""
	}

	return strings.TrimSpace(w.ListenAddr)
}

func (w *WebServer) Enabled() bool {
	return w.listenAddr() != ""
}

func (w *WebServer) bindAddr() string {
	addr := w.listenAddr()
	if addr != "" && !strings.Contains(addr, ":") {
		return "0.0.0.0:" + addr
	}

	return addr
}

// localURL is a browser-openable address for this process. Wildcard binds
// (0.0.0.0 / ::) become 127.0.0.1 so the tray/WebUI link works locally.
func (w *WebServer) localURL() string {
	if w == nil || !w.Enabled() {
		return ""
	}

	scheme := "http"
	if strings.TrimSpace(w.SSLCrtFile) != "" && strings.TrimSpace(w.SSLKeyFile) != "" {
		scheme = "https"
	}

	host, port, err := net.SplitHostPort(w.bindAddr())
	if err != nil {
		return ""
	}

	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}

	base := w.URLBase
	if base == "" {
		base = "/"
	}

	return (&url.URL{Scheme: scheme, Host: net.JoinHostPort(host, port), Path: base}).String()
}

func (w *WebServer) normalizeURLBase() {
	if w == nil {
		return
	}

	w.URLBase = strings.TrimSuffix(path.Join("/", w.URLBase), "/") + "/"
}

// validateURLBase rejects ServeMux wildcards in the configured prefix.
func (w *WebServer) validateURLBase() error {
	if w == nil {
		return nil
	}

	if strings.ContainsAny(w.URLBase, "{}") {
		return fmt.Errorf("%w: %q", errURLBaseBraces, w.URLBase)
	}

	return nil
}

func (u *Unpackerr) startWebServer() {
	if !u.Webserver.Enabled() {
		return
	}

	u.setupAdminAPIKey()
	u.logAdminAPIKey()
	u.Webserver.normalizeURLBase()

	err := u.Webserver.validateURLBase()
	if err != nil {
		u.Errorf("Web Server Failed: %v", err)
		return
	}

	u.Webserver.allow = MakeIPs(u.Webserver.Upstreams)
	u.Webserver.router = http.NewServeMux()

	if err := u.Webserver.initCookies(); err != nil {
		u.Errorf("Could not initialize session cookies: %v", err)
	}

	u.Webserver.failDelay = loginFailDelay
	u.webRoutes()

	u.Webserver.server = &http.Server{
		Addr:              u.Webserver.bindAddr(),
		Handler:           withSecurityHeaders(u.webHandler()),
		ReadTimeout:       0,
		ReadHeaderTimeout: defaultTimeout,
		WriteTimeout:      0,
		IdleTimeout:       defaultTimeout,
		ErrorLog:          u.Error,
	}

	go u.runWebServer()
}

func (w *WebServer) handle(method, route string, handler http.Handler) {
	w.router.Handle(method+" "+route, handler)
}

func (w *WebServer) handleGet(route string, handler http.HandlerFunc) {
	w.handle(http.MethodGet, route, handler)
}

func (w *WebServer) handlePost(route string, handler http.HandlerFunc) {
	w.handle(http.MethodPost, route, handler)
}

func (w *WebServer) handlePut(route string, handler http.HandlerFunc) {
	w.handle(http.MethodPut, route, handler)
}

// webHandler is the listener handler: forwarded-for, the login read deadline,
// access logs, and the cross-origin guard. Tests call this so they exercise
// the same chain the browser hits.
func (u *Unpackerr) webHandler() http.Handler {
	apache, _ := apachelog.New(`%{X-Forwarded-For}i %l - %t "%r" %>s %b "%{Referer}i" "%{User-agent}i"`)

	// The guard sits inside the access log so a rejected write is still logged.
	// Make a multiplexer because websockets can't use apache log.
	// Login deadline must wrap apachelog: its ResponseWriter does not Unwrap.
	smx := http.NewServeMux()
	smx.Handle(path.Join(u.Webserver.URLBase, "ws"), u.fixForwardedFor(u.Webserver.router))
	smx.Handle("/", u.fixForwardedFor(u.withLoginReadDeadline(
		apache.Wrap(u.withCrossOriginGuard(u.Webserver.router), u.HTTP.Writer()))))

	return smx
}

func (u *Unpackerr) webRoutes() {
	base := strings.TrimSuffix(u.Webserver.URLBase, "/")
	u.Webserver.handleGet(base+"/{$}", u.serveUI)

	if base == "" {
		u.Webserver.handleGet("/{path...}", u.serveUI)
	} else {
		u.Webserver.handleGet(base+"/{path...}", u.serveUI)
	}

	u.registerOpenAPIRoute()
	u.registerAuthRoutes()
	u.registerAPIRoutes()
	u.registerLiveWS()
	u.registerLogRoutes()

	if u.Webserver.Pprof {
		u.registerPprof()
		u.Printf(" => WARNING: pprof debug endpoints enabled at /debug/pprof/")
	}

	if !u.Webserver.Metrics {
		return
	}

	u.setupMetrics()
	metrics := u.requirePermHTTP(PermReadSystemMetrics, promhttp.Handler())
	u.Webserver.handleGet("/metrics", metrics.ServeHTTP)

	if u.Webserver.URLBase != "/" {
		// Metrics get served from both paths.
		u.Webserver.handleGet(path.Join(u.Webserver.URLBase, "/metrics"), metrics.ServeHTTP)
	}
}

// registerPprof adds Go's built-in pprof handlers for runtime profiling.
// Access heap profiles at /debug/pprof/heap, goroutine dumps at /debug/pprof/goroutine, etc.
func (u *Unpackerr) registerPprof() {
	u.Webserver.handleGet("/debug/pprof/", pprof.Index)
	u.Webserver.handleGet("/debug/pprof/cmdline", pprof.Cmdline)
	u.Webserver.handleGet("/debug/pprof/profile", pprof.Profile)
	u.Webserver.handleGet("/debug/pprof/symbol", pprof.Symbol)
	u.Webserver.handleGet("/debug/pprof/trace", pprof.Trace)
	u.Webserver.handleGet("/debug/pprof/heap", pprof.Handler("heap").ServeHTTP)
	u.Webserver.handleGet("/debug/pprof/goroutine", pprof.Handler("goroutine").ServeHTTP)
	u.Webserver.handleGet("/debug/pprof/allocs", pprof.Handler("allocs").ServeHTTP)
}

// runWebServer starts the http or https listener.
func (u *Unpackerr) runWebServer() {
	var err error

	if u.Webserver.SSLCrtFile != "" && u.Webserver.SSLKeyFile != "" {
		err = u.Webserver.server.ListenAndServeTLS(
			expandHomedir(u.Webserver.SSLCrtFile), expandHomedir(u.Webserver.SSLKeyFile))
	} else {
		err = u.Webserver.server.ListenAndServe()
	}

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		u.Errorf("Web Server Failed: %v", err)
	}
}

func (u *Unpackerr) serveUI(resp http.ResponseWriter, req *http.Request) {
	base := strings.TrimSuffix(u.Webserver.URLBase, "/")
	if base != "" {
		cloned := req.Clone(req.Context())

		path := strings.TrimPrefix(req.URL.Path, base)
		if path == "" {
			path = "/"
		}

		cloned.URL.Path = path
		req = cloned
	}

	// The SPA reads this to prefix /api and /ws (see frontend/src/lib/api.ts).
	http.SetCookie(resp, &http.Cookie{ //nolint:gosec // Not a secret; the SPA must read the prefix.
		Name:     "urlbase",
		Value:    u.Webserver.URLBase,
		Path:     u.Webserver.URLBase,
		SameSite: http.SameSiteLaxMode,
		Secure:   u.cookieSecure(req),
	})

	frontend.IndexHandler(resp, req)
}

// fixForwardedFor sets the X-Forwarded-For header to the client IP
// under specific circumstances.
func (u *Unpackerr) fixForwardedFor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:varnamelen
		if x := r.Header.Get("X-Forwarded-For"); x == "" || !u.webAllowContains(r.RemoteAddr) {
			r.Header.Set("X-Forwarded-For",
				strings.Trim(r.RemoteAddr[:strings.LastIndex(r.RemoteAddr, ":")], "[]"))
		} else if l := strings.LastIndexAny(x, ", "); l != -1 {
			r.Header.Set("X-Forwarded-For", strings.Trim(x[l:len(x)-1], ", "))
		}

		next.ServeHTTP(w, r)
	})
}

/* This is a helper method to check if an IP is in a list/cidr. */

// AllowedIPs determines who can set x-forwarded-for.
type AllowedIPs struct {
	Input []string
	Nets  []*net.IPNet
}

var _ = fmt.Stringer(AllowedIPs{})

// String turns a list of allowedIPs into a printable masterpiece.
func (n AllowedIPs) String() string {
	if len(n.Nets) < 1 {
		return "(none)"
	}

	var output string

	for network := range n.Nets {
		if output != "" {
			output += ", "
		}

		output += n.Nets[network].String()
	}

	return output
}

// Contains returns true if an IP is allowed.
func (n AllowedIPs) Contains(ipAddr string) bool {
	ipAddr = strings.Trim(ipAddr[:strings.LastIndex(ipAddr, ":")], "[]")

	for idx := range n.Nets {
		if n.Nets[idx].Contains(net.ParseIP(ipAddr)) {
			return true
		}
	}

	return false
}

// MakeIPs turns a list of CIDR strings (or plain IPs) into a list of net.IPNet.
// This "allowed" list is later used to check incoming IPs from web requests.
func MakeIPs(upstreams []string) AllowedIPs {
	allowed := AllowedIPs{
		Input: make([]string, len(upstreams)),
		Nets:  []*net.IPNet{},
	}

	for idx, ipAddr := range upstreams {
		allowed.Input[idx] = ipAddr

		if !strings.Contains(ipAddr, "/") {
			if strings.Contains(ipAddr, ":") {
				ipAddr += "/128"
			} else {
				ipAddr += "/32"
			}
		}

		if _, net, err := net.ParseCIDR(ipAddr); err == nil {
			allowed.Nets = append(allowed.Nets, net)
		}
	}

	return allowed
}
