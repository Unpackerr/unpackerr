package unpackerr

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/Unpackerr/unpackerr/pkg/configdef"
)

func TestStatsAndSystemRequireAuth(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)

	if rec := doAuth(t, unpack, http.MethodGet, "/api/stats", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stats unauth %d", rec.Code)
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/api/system", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("system unauth %d", rec.Code)
	}

	key := unpack.Webserver.adminAPIKey()
	withKey := func(req *http.Request) {
		req.Header.Set(headerAPIKey, key)
	}

	statsRec := doAuth(t, unpack, http.MethodGet, "/api/stats", "", withKey)
	if statsRec.Code != http.StatusOK {
		t.Fatalf("stats %d %s", statsRec.Code, statsRec.Body.String())
	}

	var stats Stats
	if err := json.Unmarshal(statsRec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}

	sysRec := doAuth(t, unpack, http.MethodGet, "/api/system", "", withKey)
	if sysRec.Code != http.StatusOK {
		t.Fatalf("system %d %s", sysRec.Code, sysRec.Body.String())
	}

	if !strings.Contains(sysRec.Body.String(), `"auth":"password"`) {
		t.Fatalf("system body %s", sysRec.Body.String())
	}

	var info systemInfo
	if err := json.Unmarshal(sysRec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}

	if info.ListenAddr != unpack.Webserver.bindAddr() {
		t.Fatalf("listenAddr %q", info.ListenAddr)
	}

	host, _ := os.Hostname()
	if info.Hostname != host {
		t.Fatalf("hostname %q", info.Hostname)
	}

	if info.GOOS != runtime.GOOS {
		t.Fatalf("goos %q", info.GOOS)
	}
}

func TestSystemReportsRelativeLogFolder(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.LogFile = "unpackerr.log"

	rec := doAuth(t, unpack, http.MethodGet, "/api/system", "", func(req *http.Request) {
		req.Header.Set(headerAPIKey, unpack.Webserver.adminAPIKey())
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("system %d %s", rec.Code, rec.Body.String())
	}

	var info systemInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}

	if info.Logs != "." {
		t.Fatalf("logs %q", info.Logs)
	}
}

func TestSystemReportsPortOnlyBindAddr(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Webserver.ListenAddr = " 5656 "

	rec := doAuth(t, unpack, http.MethodGet, "/api/system", "", func(req *http.Request) {
		req.Header.Set(headerAPIKey, unpack.Webserver.adminAPIKey())
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("system %d %s", rec.Code, rec.Body.String())
	}

	var info systemInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}

	if info.ListenAddr != "0.0.0.0:5656" {
		t.Fatalf("listenAddr %q", info.ListenAddr)
	}
}

func TestStatsPermissionDoesNotGrantSystem(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	statKey := strings.Repeat("S", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"stats": {Permissions: []string{PermReadSystemStats}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  "home",
		Key:   statKey,
		Roles: []string{"stats"},
	})

	withKey := func(req *http.Request) {
		req.Header.Set(headerAPIKey, statKey)
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/api/stats", "", withKey); rec.Code != http.StatusOK {
		t.Fatalf("stats %d", rec.Code)
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/api/system", "", withKey); rec.Code != http.StatusForbidden {
		t.Fatalf("system %d", rec.Code)
	}
}

func TestMetricsRequiresMetricsPermission(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Webserver.router.Handle("GET /metrics", unpack.requirePermHTTP(
		PermReadSystemMetrics,
		http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			response.WriteHeader(http.StatusOK)
			_, _ = response.Write([]byte("ok\n"))
		}),
	))

	if rec := doAuth(t, unpack, http.MethodGet, "/metrics", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("metrics unauth %d", rec.Code)
	}

	statKey := strings.Repeat("M", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"stats": {Permissions: []string{PermReadSystemStats}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  "home",
		Key:   statKey,
		Roles: []string{"stats"},
	})

	if rec := doAuth(t, unpack, http.MethodGet, "/metrics", "", func(req *http.Request) {
		req.Header.Set(headerAPIKey, statKey)
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("stats key on metrics %d", rec.Code)
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/metrics", "", func(req *http.Request) {
		req.Header.Set("Authorization", authHeaderBearer+unpack.Webserver.adminAPIKey())
	}); rec.Code != http.StatusOK {
		t.Fatalf("admin bearer metrics %d %s", rec.Code, rec.Body.String())
	}
}

func TestMetricsRejectsSessionAndProxyAuth(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Webserver.router.Handle("GET /metrics", unpack.requirePermHTTP(
		PermReadSystemMetrics,
		http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			response.WriteHeader(http.StatusOK)
		}),
	))

	payload := `{"name":"admin","kdf":"` + DeriveKDF(defaultUIUser, "correct-horse") + `"}`

	logged := doAuth(t, unpack, http.MethodPost, "/api/auth/login", payload, nil)
	if logged.Code != http.StatusOK {
		t.Fatalf("login %d %s", logged.Code, logged.Body.String())
	}

	res := logged.Result()
	_ = res.Body.Close()

	withCookie := func(req *http.Request) {
		for _, cookie := range res.Cookies() {
			req.AddCookie(cookie)
		}
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/metrics", "", withCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session metrics %d", rec.Code)
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/api/stats", "", withCookie); rec.Code != http.StatusOK {
		t.Fatalf("session stats %d", rec.Code)
	}

	unpack.Webserver.UIPassword = authNone
	unpack.Webserver.allow = MakeIPs([]string{"192.0.2.1/32"})

	if rec := doAuth(t, unpack, http.MethodGet, "/metrics", "", func(req *http.Request) {
		req.RemoteAddr = "192.0.2.1:9999"
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("proxy metrics %d", rec.Code)
	}
}

func TestConfigHelp(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)

	if rec := doAuth(t, unpack, http.MethodGet, "/api/config/help", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("help unauth %d", rec.Code)
	}

	withKey := func(req *http.Request) {
		req.Header.Set(headerAPIKey, unpack.Webserver.adminAPIKey())
	}

	helpRec := doAuth(t, unpack, http.MethodGet, "/api/config/help", "", withKey)
	if helpRec.Code != http.StatusOK {
		t.Fatalf("help %d %s", helpRec.Code, helpRec.Body.String())
	}

	var help map[string]configdef.FieldHelp
	if err := json.Unmarshal(helpRec.Body.Bytes(), &help); err != nil {
		t.Fatal(err)
	}

	if help["config.general.debug"].Short == "" {
		t.Fatalf("missing general.debug help: %+v", help["config.general.debug"])
	}

	if help["config.starr.url"].Short == "" {
		t.Fatal("missing starr.url help")
	}

	if help["config.webhook.url"].Env != "UN_WEBHOOK_0_URL" {
		t.Fatalf("webhook env %q", help["config.webhook.url"].Env)
	}

	if help["config.cmdhook.command"].Env != "UN_CMDHOOK_0_COMMAND" {
		t.Fatalf("cmdhook env %q", help["config.cmdhook.command"].Env)
	}
}

func TestLiveExport(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = "/tmp/unpackerr.conf"

	withKey := func(req *http.Request) {
		req.Header.Set(headerAPIKey, unpack.Webserver.adminAPIKey())
	}

	exportRec := doAuth(t, unpack, http.MethodGet, "/api/system/export", "", withKey)
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export %d %s", exportRec.Code, exportRec.Body.String())
	}

	var out map[string]string
	if err := json.Unmarshal(exportRec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out["text"], "Live Settings") || !strings.Contains(out["text"], unpack.ConfigFile) {
		t.Fatalf("export text %q", out["text"])
	}

	if !strings.Contains(out["text"], "Version:") ||
		!strings.Contains(out["text"], runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("export missing version/os %q", out["text"])
	}
}

func TestLiveExportOmitsWithoutConfigRead(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Webhook = instanceMap([]*WebhookConfig{{
		Name: "https://example.com/hook?token=hook-secret",
	}})
	unpack.Cmdhook = instanceMap([]*WebhookConfig{{
		Name:    "cmd",
		Command: "/usr/bin/env token=cmd-secret",
	}})

	infoKey := strings.Repeat("I", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"info": {Permissions: []string{PermReadSystemInfo}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  "info",
		Key:   infoKey,
		Roles: []string{"info"},
	})

	withKey := func(req *http.Request) {
		req.Header.Set(headerAPIKey, infoKey)
	}

	exportRec := doAuth(t, unpack, http.MethodGet, "/api/system/export", "", withKey)
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export %d %s", exportRec.Code, exportRec.Body.String())
	}

	var out map[string]string
	if err := json.Unmarshal(exportRec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	text := out["text"]
	if !strings.Contains(text, "omitted (need "+PermReadConfig(SectionWebhooks)+")") ||
		!strings.Contains(text, "omitted (need "+PermReadConfig(SectionCmdhooks)+")") {
		t.Fatalf("export missing omit lines %q", text)
	}

	if strings.Contains(text, "hook-secret") || strings.Contains(text, "cmd-secret") {
		t.Fatalf("secret leaked in export %q", text)
	}
}

func TestConfigEnv(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Config.Debug = true
	unpack.Sonarr = InstanceMap[SonarrConfig]{"0": {}}
	unpack.Sonarr["0"].APIKey = "secret-from-env"
	unpack.Sonarr["0"].HTTPPass = "basic-auth-pass"
	unpack.envUsed = map[string]string{ //nolint:gosec // test fixtures, not live secrets
		"DEBUG":              "true",
		"SONARR_0_API_KEY":   "secret-from-env",
		"SONARR_0_HTTP_PASS": "basic-auth-pass",
	}

	if rec := doAuth(t, unpack, http.MethodGet, "/api/config/env", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("env unauth %d", rec.Code)
	}

	admin := getEnvMap(t, unpack, unpack.Webserver.adminAPIKey())
	if admin["DEBUG"] != "true" || admin["SONARR_0_API_KEY"] != "secret-from-env" ||
		admin["SONARR_0_HTTP_PASS"] != "basic-auth-pass" {
		t.Fatalf("admin env %v", admin)
	}

	readKey := strings.Repeat("E", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"envread": {Permissions: []string{PermReadConfig(SectionGeneral)}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  "envread",
		Key:   readKey,
		Roles: []string{"envread"},
	})

	limited := getEnvMap(t, unpack, readKey)
	if limited["DEBUG"] != "true" {
		t.Fatalf("limited env %v", limited)
	}

	if _, ok := limited["SONARR_0_API_KEY"]; ok {
		t.Fatalf("general reader saw sonarr env %v", limited)
	}

	if _, ok := limited["SONARR_0_HTTP_PASS"]; ok {
		t.Fatalf("general reader saw sonarr env %v", limited)
	}
}

func TestConfigEnvUIPasswordAlwaysRedacted(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.envUsed = map[string]string{
		"WEBSERVER_UI_PASSWORD": "admin:supersecret123",
	}

	rec := doAuth(t, unpack, http.MethodGet, "/api/config/env", "", func(req *http.Request) {
		req.Header.Set(headerAPIKey, unpack.Webserver.adminAPIKey())
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("env %d %s", rec.Code, rec.Body.String())
	}

	var admin map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &admin); err != nil {
		t.Fatal(err)
	}

	if _, ok := admin["WEBSERVER_UI_PASSWORD"]; !ok {
		t.Fatal("ui password env key must remain so the UI can lock the field")
	}

	if admin["WEBSERVER_UI_PASSWORD"] != "" {
		t.Fatalf("ui password env must stay redacted: %v", admin)
	}
}

func TestConfigEnvRedactsHookHeaders(t *testing.T) {
	t.Parallel()

	unpack := hookHeaderEnvUnpackerr(t)

	admin := getEnvMap(t, unpack, unpack.Webserver.adminAPIKey())
	if admin["WEBHOOK_discord_HEADERS_Authorization"] != "Bearer tok" ||
		admin["WEBHOOK_discord_HEADERS_Title"] != "Unpackerr" {
		t.Fatalf("admin env %v", admin)
	}

	limited := getEnvMap(t, unpack, addEnvRole(t, unpack, "envread", "H", PermReadConfig(SectionGeneral)))
	if len(limited) != 0 {
		t.Fatalf("general reader saw webhook env %v", limited)
	}

	assertWebhookHeaderEnv(t, getEnvMap(t, unpack,
		addEnvRole(t, unpack, "hookread", "W", PermReadConfig(SectionWebhooks))))
}

func hookHeaderEnvUnpackerr(t *testing.T) *Unpackerr {
	t.Helper()

	unpack := testAuthUnpackerr(t)
	unpack.envUsed = map[string]string{
		"WEBHOOK_discord_HEADERS_Authorization":           "Bearer tok",
		"WEBHOOK_discord_HEADERS_CF-Access-Client-Secret": "shh",
		"WEBHOOK_discord_HEADERS_X-Api-Key":               "secret",
		"WEBHOOK_discord_HEADERS_Title":                   "Unpackerr",
		"WEBHOOK_discord_HEADERS_CF-Access-Client-Id":     "id",
	}

	return unpack
}

func addEnvRole(t *testing.T, unpack *Unpackerr, name, prefix, perm string) string {
	t.Helper()

	key := strings.Repeat(prefix, apiKeyMinLen)

	if unpack.Webserver.Roles == nil {
		unpack.Webserver.Roles = map[string]Role{}
	}

	unpack.Webserver.Roles[name] = Role{Permissions: []string{perm}}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  name,
		Key:   key,
		Roles: []string{name},
	})

	return key
}

func assertWebhookHeaderEnv(t *testing.T, hooks map[string]string) {
	t.Helper()

	if hooks["WEBHOOK_discord_HEADERS_Authorization"] != "" ||
		hooks["WEBHOOK_discord_HEADERS_CF-Access-Client-Secret"] != "" ||
		hooks["WEBHOOK_discord_HEADERS_X-Api-Key"] != "" {
		t.Fatalf("webhook reader leaked header secrets %v", hooks)
	}

	if _, ok := hooks["WEBHOOK_discord_HEADERS_Authorization"]; !ok {
		t.Fatalf("webhook reader lost secret header keys %v", hooks)
	}

	if hooks["WEBHOOK_discord_HEADERS_Title"] != "Unpackerr" ||
		hooks["WEBHOOK_discord_HEADERS_CF-Access-Client-Id"] != "id" {
		t.Fatalf("webhook reader hid non-secrets %v", hooks)
	}
}

func TestConfigEnvFilteredBySection(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.Config.Debug = true
	unpack.Passwords = StringSlice{"archive-secret"}
	unpack.Sonarr = InstanceMap[SonarrConfig]{"0": {}}
	unpack.Sonarr["0"].URL = "http://127.0.0.1:8989"
	unpack.Sonarr["0"].APIKey = "secret-from-env"
	unpack.Webhook = InstanceMap[WebhookConfig]{
		"0": {URL: "https://hooks.example/secret"},
	}
	unpack.envUsed = map[string]string{
		"DEBUG":            "true",
		"PASSWORD_0":       "archive-secret",
		"SONARR_0_URL":     "http://127.0.0.1:8989",
		"SONARR_0_API_KEY": "secret-from-env",
		"WEBHOOK_0_URL":    "https://hooks.example/secret",
		"UNMATCHED_THING":  "nope",
	}

	statsKey := strings.Repeat("S", apiKeyMinLen)
	sonarrKey := strings.Repeat("N", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"stats":  {Permissions: []string{PermReadSystemStats}},
		"sonarr": {Permissions: []string{PermReadConfig(SectionSonarr)}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys,
		APIKey{Name: "stats", Key: statsKey, Roles: []string{"stats"}},
		APIKey{Name: "sonarr", Key: sonarrKey, Roles: []string{"sonarr"}},
	)

	stats := getEnvMap(t, unpack, statsKey)
	if len(stats) != 0 {
		t.Fatalf("stats key saw env %v", stats)
	}

	sonarr := getEnvMap(t, unpack, sonarrKey)
	if sonarr["SONARR_0_URL"] != "http://127.0.0.1:8989" || sonarr["SONARR_0_API_KEY"] != "" {
		t.Fatalf("sonarr env %v", sonarr)
	}

	if _, ok := sonarr["WEBHOOK_0_URL"]; ok {
		t.Fatalf("sonarr reader saw webhook env %v", sonarr)
	}

	if _, ok := sonarr["DEBUG"]; ok {
		t.Fatalf("sonarr reader saw general env %v", sonarr)
	}

	if _, ok := sonarr["PASSWORD_0"]; ok {
		t.Fatalf("sonarr reader saw password env %v", sonarr)
	}

	assertGeneralPasswordEnv(t, unpack)
}

func assertGeneralPasswordEnv(t *testing.T, unpack *Unpackerr) {
	t.Helper()

	generalKey := strings.Repeat("G", apiKeyMinLen)
	unpack.Webserver.Roles["general"] = Role{Permissions: []string{PermReadConfig(SectionGeneral)}}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  "general",
		Key:   generalKey,
		Roles: []string{"general"},
	})

	general := getEnvMap(t, unpack, generalKey)
	if general["DEBUG"] != "true" {
		t.Fatalf("general env %v", general)
	}

	if val, ok := general["PASSWORD_0"]; !ok || val != "" {
		t.Fatalf("general reader lost indexed password env %v", general)
	}

	admin := getEnvMap(t, unpack, unpack.Webserver.adminAPIKey())
	if admin["WEBHOOK_0_URL"] != "https://hooks.example/secret" || admin["UNMATCHED_THING"] != "nope" {
		t.Fatalf("admin env %v", admin)
	}

	if admin["PASSWORD_0"] != "archive-secret" {
		t.Fatalf("admin password env %v", admin)
	}
}

func getEnvMap(t *testing.T, unpack *Unpackerr, key string) map[string]string {
	t.Helper()

	rec := doAuth(t, unpack, http.MethodGet, "/api/config/env", "", func(req *http.Request) {
		req.Header.Set(headerAPIKey, key)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("env %d %s", rec.Code, rec.Body.String())
	}

	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestEnvOwnersUseConfigFields(t *testing.T) {
	t.Parallel()

	owners := envOwners(map[string]string{
		"DEBUG":                 "true",
		"PASSWORD_0":            "one",
		"PASSWORD":              "one",
		"SONARR_0_URL":          "http://127.0.0.1:8989",
		"SONARR_0_PATHS":        "/downloads",
		"WEBSERVER_LISTEN_ADDR": "127.0.0.1:5656",
		"WEBHOOK_0_IGNORE_SSL":  "false",
		"UNMATCHED_THING":       "nope",
	})

	if owners["DEBUG"] != SectionGeneral || owners["PASSWORD_0"] != SectionGeneral ||
		owners["PASSWORD"] != SectionGeneral {
		t.Fatalf("general owners %v", owners)
	}

	if owners["SONARR_0_URL"] != SectionSonarr || owners["SONARR_0_PATHS"] != SectionSonarr {
		t.Fatalf("sonarr owners %v", owners)
	}

	if owners["WEBSERVER_LISTEN_ADDR"] != SectionWebserver {
		t.Fatalf("webserver owners %v", owners)
	}

	if owners["WEBHOOK_0_IGNORE_SSL"] != SectionWebhooks {
		t.Fatalf("webhook owners %v", owners)
	}

	if _, ok := owners["UNMATCHED_THING"]; ok {
		t.Fatalf("unknown key mapped: %v", owners)
	}
}

func TestEnvOwnersSurviveMissingLiveInstance(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.envUsed = map[string]string{
		"SONARR_0_URL":         "http://127.0.0.1:8989",
		"WEBHOOK_0_IGNORE_SSL": "false",
	}
	unpack.Sonarr = nil
	unpack.Webhook = nil

	key := strings.Repeat("N", apiKeyMinLen)
	unpack.Webserver.Roles = map[string]Role{
		"reader": {Permissions: []string{
			PermReadConfig(SectionSonarr),
			PermReadConfig(SectionWebhooks),
		}},
	}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name: "reader", Key: key, Roles: []string{"reader"},
	})

	got := getEnvMap(t, unpack, key)
	if got["SONARR_0_URL"] != "http://127.0.0.1:8989" || got["WEBHOOK_0_IGNORE_SSL"] != "false" {
		t.Fatalf("section reader lost startup env %v", got)
	}
}
