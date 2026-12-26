package unpackerr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golift.io/starr"
)

func roleKey(t *testing.T, unpack *Unpackerr, name string, perms ...string) string {
	t.Helper()

	key := strings.Repeat(name[:1], apiKeyMinLen)

	if unpack.Webserver.Roles == nil {
		unpack.Webserver.Roles = map[string]Role{}
	}

	unpack.Webserver.Roles[name] = Role{Permissions: perms}
	unpack.Webserver.APIKeys = append(unpack.Webserver.APIKeys, APIKey{
		Name:  name,
		Key:   key,
		Roles: []string{name},
	})

	return key
}

func withRole(key string) func(*http.Request) {
	return func(req *http.Request) {
		req.Header.Set(headerAPIKey, key)
	}
}

func TestWebserverWriteRequiresAdmin(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()

	key := roleKey(t, unpack, "webwriter", PermWriteConfig(SectionWebserver), PermReadConfig(SectionWebserver))
	web := getWebserverPUT(t, unpack)

	denied := doAuth(t, unpack, http.MethodPut, "/api/config/webserver", mustWebPUT(t, web, ""), withRole(key))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("role webserver put %d %s", denied.Code, denied.Body.String())
	}

	allowed := doAuth(t, unpack, http.MethodPut, "/api/config/webserver",
		mustWebPUT(t, web, DeriveKDF(defaultUIUser, "correct-horse")), putKey(unpack))
	if allowed.Code != http.StatusOK {
		t.Fatalf("admin webserver put %d %s", allowed.Code, allowed.Body.String())
	}
}

func TestRoleCannotReadTemplatePath(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("template-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	hit := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hit = true
	}))
	t.Cleanup(server.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "hookwriter", PermWriteConfig(SectionWebhooks), PermReadConfig(SectionWebhooks))

	body := mustJSON(t, map[string]string{"slug": "one", "url": server.URL, "templatePath": secret})

	test := doAuth(t, unpack, http.MethodPost, "/api/config/webhooks/test", body, withRole(key))
	if test.Code != http.StatusForbidden {
		t.Fatalf("template test %d %s", test.Code, test.Body.String())
	}

	put := doAuth(t, unpack, http.MethodPut, "/api/config/webhooks",
		mustJSON(t, map[string]any{"one": map[string]string{"url": server.URL, "templatePath": secret}}),
		withRole(key))
	if put.Code != http.StatusForbidden {
		t.Fatalf("template put %d %s", put.Code, put.Body.String())
	}

	if hit {
		t.Fatal("template path test reached the receiver")
	}
}

func TestRoleCannotAddFilepathSecret(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "nick.txt")
	if err := os.WriteFile(secret, []byte("nick-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	hit := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hit = true
	}))
	t.Cleanup(server.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "hookwriter", PermWriteConfig(SectionWebhooks))

	body := mustJSON(t, map[string]string{
		"slug": "one", "url": server.URL, "nickname": filePrefix + secret,
	})

	test := doAuth(t, unpack, http.MethodPost, "/api/config/webhooks/test", body, withRole(key))
	if test.Code != http.StatusForbidden {
		t.Fatalf("filepath test %d %s", test.Code, test.Body.String())
	}

	if hit {
		t.Fatal("filepath test reached the receiver")
	}
}

func TestFilepathErrorDoesNotEchoExpandedValue(t *testing.T) {
	t.Parallel()

	secret := "expanded-folder-secret"

	path := filepath.Join(t.TempDir(), "folder.txt")
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "folderwriter", PermWriteConfig(SectionFolders))

	body := mustJSON(t, map[string]any{
		"buffer": 20000,
		"folder": map[string]any{"tv": map[string]string{"path": filePrefix + path, "maxBytes": "nope"}},
	})

	role := doAuth(t, unpack, http.MethodPut, "/api/config/folders", body, withRole(key))
	if role.Code != http.StatusForbidden {
		t.Fatalf("role folder put %d %s", role.Code, role.Body.String())
	}

	admin := doAuth(t, unpack, http.MethodPut, "/api/config/folders", body, putKey(unpack))
	if admin.Code != http.StatusBadRequest {
		t.Fatalf("admin folder put %d %s", admin.Code, admin.Body.String())
	}

	if strings.Contains(admin.Body.String(), secret) {
		t.Fatalf("admin error echoed expanded path: %s", admin.Body.String())
	}
}

func TestChangedURLDoesNotSendStoredSecret(t *testing.T) {
	t.Parallel()

	var sawKey, sawAuth, sawToken string

	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(origin.Close)

	dest := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, req *http.Request) {
		sawKey = req.Header.Get("X-Api-Key")
		sawAuth = req.Header.Get("Authorization")
		sawToken = req.Header.Get("X-Token")

		response.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(dest.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	storedKey := strings.Repeat("k", apiKeyMinLength)
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: origin.URL, APIKey: storedKey}}},
	}
	unpack.Webhook = InstanceMap[WebhookConfig]{
		"hook": {URL: origin.URL, Token: "stored-token", Headers: map[string]string{"X-Token": "stored-token"}},
	}
	unpack.snapshotFileConfig()

	sonarrRole := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	starr := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		`{"slug":"tv","url":"`+dest.URL+`"}`, withRole(sonarrRole))
	if starr.Code == http.StatusOK {
		t.Fatalf("changed starr url succeeded: %s", starr.Body.String())
	}

	if sawKey != "" || sawAuth != "" {
		t.Fatalf("stored starr secret sent: key %q auth %q", sawKey, sawAuth)
	}

	hookRole := roleKey(t, unpack, "webhookwriter", PermWriteConfig(SectionWebhooks))

	hook := doAuth(t, unpack, http.MethodPost, "/api/config/webhooks/test",
		`{"slug":"hook","url":"`+dest.URL+`"}`, withRole(hookRole))
	if hook.Code != http.StatusOK {
		t.Fatalf("changed webhook url %d %s", hook.Code, hook.Body.String())
	}

	if sawToken != "" {
		t.Fatalf("stored webhook token sent: %q", sawToken)
	}
}

func TestRoleCanRoundTripStoredFilepath(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "key.txt")

	storedKey := strings.Repeat("z", apiKeyMinLength)
	if err := os.WriteFile(secret, []byte(storedKey), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: "http://127.0.0.1:8989", APIKey: filePrefix + secret}}},
	}
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "sonarrwriter", PermReadConfig(SectionSonarr), PermWriteConfig(SectionSonarr))

	got := doAuth(t, unpack, http.MethodGet, "/api/config/sonarr", "", withRole(key))
	if got.Code != http.StatusOK {
		t.Fatalf("get %d %s", got.Code, got.Body.String())
	}

	put := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr", got.Body.String(), withRole(key))
	if put.Code != http.StatusOK {
		t.Fatalf("round trip %d %s", put.Code, put.Body.String())
	}
}

func TestRoleCannotMoveEnvKeyedURL(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{
			URL:    "http://127.0.0.1:8989",
			APIKey: strings.Repeat("k", apiKeyMinLength),
		}}},
	}
	unpack.envUsed = map[string]string{"SONARR_TV_API_KEY": strings.Repeat("k", apiKeyMinLength)}
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr), PermReadConfig(SectionSonarr))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr",
		`{"tv":{"url":"http://127.0.0.1:9","apiKey":"`+strings.Repeat("k", apiKeyMinLength)+`"}}`,
		withRole(key))
	if put.Code != http.StatusForbidden {
		t.Fatalf("env url put %d %s", put.Code, put.Body.String())
	}
}

func TestGuardFileRefTable(t *testing.T) {
	t.Parallel()

	stored := InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: "http://sonarr", APIKey: "filepath:/secret"}}},
	}

	next, err := decodeInstances[SonarrConfig](json.RawMessage(
		`{"tv":{"url":"http://sonarr","apiKey":"filepath:/secret"}}`))
	if err != nil {
		t.Fatal(err)
	}

	if err := checkTypedFileRefs(SectionSonarr, stored, next); err != nil {
		t.Fatalf("unchanged filepath: %v", err)
	}

	renamed, err := decodeInstances[SonarrConfig](json.RawMessage(
		`{"movies":{"url":"http://sonarr","apiKey":"filepath:/secret"}}`))
	if err != nil {
		t.Fatal(err)
	}

	if err := checkTypedFileRefs(SectionSonarr, stored, renamed); err == nil {
		t.Fatal("renamed slug kept a new filepath")
	}

	literal, err := decodeInstances[SonarrConfig](json.RawMessage(
		`{"tv":{"url":"http://sonarr","apiKey":"literal-key-value"}}`))
	if err != nil {
		t.Fatal(err)
	}

	if err := checkTypedFileRefs(SectionSonarr, stored, literal); err != nil {
		t.Fatalf("removing filepath: %v", err)
	}

	moved, err := decodeInstances[SonarrConfig](json.RawMessage(
		`{"tv":{"URL":"http://evil","apiKey":"filepath:/secret"}}`))
	if err != nil {
		t.Fatal(err)
	}

	if err := checkTypedURLLocks(SectionSonarr, stored, moved, nil); err == nil {
		t.Fatal("case-variant url bypassed the lock")
	}
}

func TestRoleCannotBypassLocksWithCase(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()

	hookKey := roleKey(t, unpack, "hookwriter", PermWriteConfig(SectionWebhooks), PermReadConfig(SectionWebhooks))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/webhooks",
		`{"one":{"url":"http://127.0.0.1/hook","TemplatePath":"/tmp/other.tmpl"}}`, withRole(hookKey))
	if put.Code != http.StatusForbidden {
		t.Fatalf("TemplatePath put %d %s", put.Code, put.Body.String())
	}

	generalKey := roleKey(t, unpack, "generalwriter", PermWriteConfig(SectionGeneral), PermReadConfig(SectionGeneral))

	got := doAuth(t, unpack, http.MethodGet, "/api/config/general", "", withRole(generalKey))
	if got.Code != http.StatusOK {
		t.Fatalf("general get %d %s", got.Code, got.Body.String())
	}

	var general map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &general); err != nil {
		t.Fatal(err)
	}

	general["LogFile"] = "/tmp/role.log"
	delete(general, "logFile")

	body, err := json.Marshal(general)
	if err != nil {
		t.Fatal(err)
	}

	changed := doAuth(t, unpack, http.MethodPut, "/api/config/general", string(body), withRole(generalKey))
	if changed.Code != http.StatusForbidden {
		t.Fatalf("LogFile put %d %s", changed.Code, changed.Body.String())
	}
}

func TestChangedURLRejectsRepostedFilepath(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "key.txt")

	storedKey := strings.Repeat("z", apiKeyMinLength)
	if err := os.WriteFile(secret, []byte(storedKey), 0o600); err != nil {
		t.Fatal(err)
	}

	var sawKey string

	dest := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		sawKey = req.Header.Get("X-Api-Key")
	}))
	t.Cleanup(dest.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{
			URL:    "http://127.0.0.1:8989",
			APIKey: filePrefix + secret,
		}}},
	}
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	test := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		mustJSON(t, map[string]string{"slug": "tv", "url": dest.URL, "apiKey": filePrefix + secret}),
		withRole(key))
	if test.Code != http.StatusForbidden {
		t.Fatalf("reposted filepath test %d %s", test.Code, test.Body.String())
	}

	if sawKey != "" {
		t.Fatalf("expanded filepath sent to new url: %q", sawKey)
	}
}

func TestRoleCannotBorrowFilepathAcrossSlugCase(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(secret, []byte(strings.Repeat("z", apiKeyMinLength)), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: "http://127.0.0.1:8989", APIKey: filePrefix + secret}}},
	}
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr",
		mustJSON(t, map[string]any{"TV": map[string]string{
			"url": "http://127.0.0.1:9", "apiKey": filePrefix + secret,
		}}),
		withRole(key))
	if put.Code != http.StatusForbidden {
		t.Fatalf("case slug put %d %s", put.Code, put.Body.String())
	}
}

func TestRoleCannotHideFilepathInDuplicateHeaders(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "hookwriter", PermWriteConfig(SectionWebhooks))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/webhooks",
		`{"one":{"url":"http://127.0.0.1/hook","headers":{"X-Leak":"filepath:/secret"},"headers":{}}}`,
		withRole(key))
	if put.Code != http.StatusForbidden {
		t.Fatalf("duplicate headers put %d %s", put.Code, put.Body.String())
	}
}

func TestFilepathMaxBytesErrorHidesFileContents(t *testing.T) {
	t.Parallel()

	contents := "bad\"size\\path\nvalue"

	path := filepath.Join(t.TempDir(), "max.txt")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()

	body := mustJSON(t, map[string]any{
		"buffer": 20000,
		"folder": map[string]any{"tv": map[string]string{"path": t.TempDir(), "maxBytes": filePrefix + path}},
	})

	admin := doAuth(t, unpack, http.MethodPut, "/api/config/folders", body, putKey(unpack))
	if admin.Code != http.StatusBadRequest {
		t.Fatalf("admin folder put %d %s", admin.Code, admin.Body.String())
	}

	if strings.Contains(admin.Body.String(), contents) ||
		strings.Contains(admin.Body.String(), "bad") ||
		strings.Contains(admin.Body.String(), `bad\"size`) {
		t.Fatalf("admin error echoed maxBytes file: %s", admin.Body.String())
	}
}

func TestDestinationsDiffer(t *testing.T) {
	t.Parallel()

	urlFile := filepath.Join(t.TempDir(), "url.txt")
	if err := os.WriteFile(urlFile, []byte("http://file"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		posted, live string
		changed      bool
	}{
		{posted: "", live: "http://live", changed: false},
		{posted: "http://live", live: "http://live", changed: false},
		{posted: filePrefix + urlFile, live: "http://file", changed: false},
		{posted: filePrefix + urlFile, live: "http://live", changed: true},
		{posted: "http://file", live: "http://live", changed: true},
		{posted: "http://other", live: "http://file", changed: true},
	}

	for _, testCase := range cases {
		got, err := destinationsDiffer(SectionSonarr, testCase.posted, testCase.live)
		if err != nil {
			t.Fatalf("posted %q live %q: %v", testCase.posted, testCase.live, err)
		}

		if got != testCase.changed {
			t.Fatalf("posted %q live %q: got %v want %v",
				testCase.posted, testCase.live, got, testCase.changed)
		}
	}
}

func TestEnvOnlyChangedURLDoesNotSendLiveSecret(t *testing.T) {
	t.Parallel()

	var sawKey, sawToken string

	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(origin.Close)

	dest := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, req *http.Request) {
		sawKey = req.Header.Get("X-Api-Key")
		sawToken = req.Header.Get("X-Token")

		response.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(dest.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	storedKey := strings.Repeat("k", apiKeyMinLength)
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: origin.URL, APIKey: storedKey}}},
	}
	unpack.Webhook = InstanceMap[WebhookConfig]{
		"hook": {URL: origin.URL, Token: "stored-token", Headers: map[string]string{"X-Token": "stored-token"}},
	}

	sonarrRole := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	starr := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		mustJSON(t, map[string]string{"slug": "tv", "url": dest.URL}), withRole(sonarrRole))
	if starr.Code == http.StatusOK {
		t.Fatalf("env-only starr url succeeded: %s", starr.Body.String())
	}

	if sawKey != "" {
		t.Fatalf("env-only starr secret sent: %q", sawKey)
	}

	hookRole := roleKey(t, unpack, "webhookwriter", PermWriteConfig(SectionWebhooks))

	hook := doAuth(t, unpack, http.MethodPost, "/api/config/webhooks/test",
		mustJSON(t, map[string]string{"slug": "hook", "url": dest.URL}), withRole(hookRole))
	if hook.Code != http.StatusOK {
		t.Fatalf("env-only webhook url %d %s", hook.Code, hook.Body.String())
	}

	if sawToken != "" {
		t.Fatalf("env-only webhook token sent: %q", sawToken)
	}
}

func TestEnvURLOverrideDoesNotSendLiveSecretToFileURL(t *testing.T) {
	t.Parallel()

	var sawKey string

	fileURL := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		sawKey = req.Header.Get("X-Api-Key")
	}))
	t.Cleanup(fileURL.Close)

	liveURL := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(liveURL.Close)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	storedKey := strings.Repeat("k", apiKeyMinLength)
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: fileURL.URL, APIKey: storedKey}}},
	}
	unpack.snapshotFileConfig()
	unpack.Sonarr["tv"].URL = liveURL.URL

	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	test := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		mustJSON(t, map[string]string{"slug": "tv", "url": fileURL.URL}), withRole(key))
	if test.Code == http.StatusOK {
		t.Fatalf("file url override test succeeded: %s", test.Body.String())
	}

	if sawKey != "" {
		t.Fatalf("live secret sent to file url: %q", sawKey)
	}
}

func TestRoleCanTestStoredFilepathURL(t *testing.T) {
	t.Parallel()

	var sawKey string

	origin := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		sawKey = req.Header.Get("X-Api-Key")
	}))
	t.Cleanup(origin.Close)

	urlFile := filepath.Join(t.TempDir(), "url.txt")
	if err := os.WriteFile(urlFile, []byte(origin.URL), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	storedKey := strings.Repeat("z", apiKeyMinLength)
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: filePrefix + urlFile, APIKey: storedKey}}},
	}
	unpack.snapshotFileConfig()
	unpack.Sonarr["tv"].URL = origin.URL

	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	test := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		mustJSON(t, map[string]string{"slug": "tv", "url": filePrefix + urlFile}), withRole(key))
	if test.Code == http.StatusForbidden {
		t.Fatalf("filepath url round-trip %d %s", test.Code, test.Body.String())
	}

	if sawKey != storedKey {
		t.Fatalf("filepath url test key %q", sawKey)
	}
}

func TestRoleCanClearHooksConfig(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()
	key := roleKey(t, unpack, "hookswriter", PermWriteConfig(SectionHooks), PermReadConfig(SectionHooks))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/hooks", `{}`, withRole(key))
	if put.Code != http.StatusOK {
		t.Fatalf("empty hooks put %d %s", put.Code, put.Body.String())
	}
}

func TestRoleCanUseTemplatePathMapKeys(t *testing.T) {
	t.Parallel()

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.snapshotFileConfig()

	hookKey := roleKey(t, unpack, "hookwriter", PermWriteConfig(SectionWebhooks), PermReadConfig(SectionWebhooks))

	put := doAuth(t, unpack, http.MethodPut, "/api/config/webhooks",
		mustJSON(t, map[string]any{"one": map[string]any{
			"url": "http://127.0.0.1/hook", "headers": map[string]string{"templatePath": "value"},
		}}),
		withRole(hookKey))
	if put.Code != http.StatusOK {
		t.Fatalf("header templatePath put %d %s", put.Code, put.Body.String())
	}

	hooksKey := roleKey(t, unpack, "payloadwriter", PermWriteConfig(SectionHooks), PermReadConfig(SectionHooks))

	hooks := doAuth(t, unpack, http.MethodPut, "/api/config/hooks",
		mustJSON(t, map[string]any{"customIDs": map[string]string{"templatePath": "value"}}),
		withRole(hooksKey))
	if hooks.Code != http.StatusOK {
		t.Fatalf("customIDs templatePath put %d %s", hooks.Code, hooks.Body.String())
	}
}

func TestStarrPutErrorHidesExpandedFileValues(t *testing.T) {
	t.Parallel()

	expandedURL := "http://expanded-starr-url.example"

	urlFile := filepath.Join(t.TempDir(), "url.txt")
	if err := os.WriteFile(urlFile, []byte(expandedURL), 0o600); err != nil {
		t.Fatal(err)
	}

	expandedName := "expanded-starr-name"

	nameFile := filepath.Join(t.TempDir(), "name.txt")
	if err := os.WriteFile(nameFile, []byte(expandedName), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{
			Config:   starr.Config{URL: filePrefix + urlFile, APIKey: strings.Repeat("k", apiKeyMinLength)},
			Name:     filePrefix + nameFile,
			MaxBytes: "10GB",
		}},
	}
	unpack.snapshotFileConfig()

	badMax := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr",
		mustJSON(t, map[string]any{"tv": map[string]string{
			"url": filePrefix + urlFile, "apiKey": strings.Repeat("k", apiKeyMinLength),
			"name": filePrefix + nameFile, "maxBytes": "nope",
		}}),
		putKey(unpack))
	if badMax.Code != http.StatusBadRequest {
		t.Fatalf("maxBytes put %d %s", badMax.Code, badMax.Body.String())
	}

	if strings.Contains(badMax.Body.String(), expandedURL) || strings.Contains(badMax.Body.String(), expandedName) {
		t.Fatalf("maxBytes error echoed expanded file: %s", badMax.Body.String())
	}

	shortKey := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr",
		mustJSON(t, map[string]any{"tv": map[string]string{
			"url": "http://127.0.0.1:8989", "apiKey": "short", "name": filePrefix + nameFile,
		}}),
		putKey(unpack))
	if shortKey.Code != http.StatusBadRequest {
		t.Fatalf("short key put %d %s", shortKey.Code, shortKey.Body.String())
	}

	if strings.Contains(shortKey.Body.String(), expandedName) {
		t.Fatalf("short key error echoed expanded name: %s", shortKey.Body.String())
	}
}

func TestFilepathURLOverrideDoesNotSendLiveSecret(t *testing.T) {
	t.Parallel()

	var fileHits, liveHits int

	fileDest := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Api-Key") != "" {
			fileHits++
		}
	}))
	t.Cleanup(fileDest.Close)

	liveDest := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Api-Key") != "" {
			liveHits++
		}
	}))
	t.Cleanup(liveDest.Close)

	urlFile := filepath.Join(t.TempDir(), "url.txt")
	if err := os.WriteFile(urlFile, []byte(fileDest.URL), 0o600); err != nil {
		t.Fatal(err)
	}

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	storedKey := strings.Repeat("k", apiKeyMinLength)
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{Config: starr.Config{URL: filePrefix + urlFile, APIKey: storedKey}}},
	}
	unpack.snapshotFileConfig()
	unpack.Sonarr["tv"].URL = liveDest.URL

	key := roleKey(t, unpack, "sonarrwriter", PermWriteConfig(SectionSonarr))

	test := doAuth(t, unpack, http.MethodPost, "/api/config/sonarr/test",
		mustJSON(t, map[string]string{"slug": "tv", "url": filePrefix + urlFile}), withRole(key))
	if test.Code != http.StatusForbidden {
		t.Fatalf("filepath override test %d %s", test.Code, test.Body.String())
	}

	if fileHits != 0 || liveHits != 0 {
		t.Fatalf("live secret sent: file %d live %d", fileHits, liveHits)
	}
}

func TestEnvOverlayPutErrorHidesExpandedName(t *testing.T) {
	expandedName := "env-expanded\nstarr-name"

	nameFile := filepath.Join(t.TempDir(), "name.txt")
	if err := os.WriteFile(nameFile, []byte(expandedName), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("UN_SONARR_TV_NAME", filePrefix+nameFile)

	unpack := testAuthUnpackerr(t)
	unpack.ConfigFile = filepath.Join(t.TempDir(), "unpackerr.conf")
	unpack.envUsed = map[string]string{"SONARR_TV_NAME": filePrefix + nameFile}
	unpack.Sonarr = InstanceMap[SonarrConfig]{
		"tv": {StarrConfig: StarrConfig{
			Config: starr.Config{URL: "http://127.0.0.1:8989", APIKey: strings.Repeat("k", apiKeyMinLength)},
		}},
	}
	unpack.snapshotFileConfig()

	put := doAuth(t, unpack, http.MethodPut, "/api/config/sonarr",
		mustJSON(t, map[string]any{"tv": map[string]string{
			"url": "http://127.0.0.1:8989", "apiKey": strings.Repeat("k", apiKeyMinLength),
		}}),
		putKey(unpack))
	if put.Code != http.StatusBadRequest {
		t.Fatalf("env name put %d %s", put.Code, put.Body.String())
	}

	if strings.Contains(put.Body.String(), "env-expanded") || strings.Contains(put.Body.String(), "starr-name") {
		t.Fatalf("env overlay error echoed expanded name: %s", put.Body.String())
	}
}

func TestUnchangedFileBackedNotifiarrURL(t *testing.T) {
	t.Parallel()

	const key = "00000000-0000-4000-8000-000000000000"

	urlFile := filepath.Join(t.TempDir(), "url.txt")

	rawURL := "https://notifiarr.com/api/v1/notification/unpackerr/" + key
	if err := os.WriteFile(urlFile, []byte(rawURL), 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := destinationsDiffer(SectionWebhooks, filePrefix+urlFile,
		"https://notifiarr.com/api/v1/notification/unpackerr")
	if err != nil {
		t.Fatal(err)
	}

	if changed {
		t.Fatal("normalized Notifiarr URL counted as a destination change")
	}
}
