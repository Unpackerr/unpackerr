package unpackerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var (
	errConfigGuard = errors.New("forbidden")
	errFolderPath  = errors.New("folder path is invalid")
)

// guardConfigPut rejects a non-admin write that adds a file reference or
// moves a URL that still has a stored file or env secret.
func (u *Unpackerr) guardConfigPut(section ConfigSection, raw json.RawMessage) error {
	u.configMu.RLock()
	stored := u.fileSectionJSONLocked(section)
	env := u.envUsed
	u.configMu.RUnlock()

	return checkSectionWrite(section, stored, raw, env)
}

// guardConfigTest rejects new file references. A changed URL returns
// postedOnly so the probe does not reuse stored secrets.
func (u *Unpackerr) guardConfigTest(section ConfigSection, body configTestRequest) (bool, error) {
	u.configMu.RLock()
	stored := u.fileSectionJSONLocked(section)
	liveURL := u.liveInstanceURLLocked(section, strings.TrimSpace(body.Slug))
	u.configMu.RUnlock()

	if err := checkTestFileRefs(stored, body); err != nil {
		return false, err
	}

	posted := strings.TrimSpace(body.URL)
	if posted != "" && liveURL != "" && posted != liveURL {
		if err := rejectPostedFileRefs(body); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

func (u *Unpackerr) fileSectionJSONLocked(section ConfigSection) json.RawMessage {
	if u.fileConfig == nil {
		return json.RawMessage(`{}`)
	}

	payload := configSectionFrom(cloneConfig(u.fileConfig), section)

	raw, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(`{}`)
	}

	return raw
}

func (u *Unpackerr) liveInstanceURLLocked(section ConfigSection, slug string) string {
	if slug == "" || u.Config == nil {
		return ""
	}

	switch section {
	case SectionSonarr:
		return starrURL(u.Sonarr, slug)
	case SectionRadarr:
		return starrURL(u.Radarr, slug)
	case SectionLidarr:
		return starrURL(u.Lidarr, slug)
	case SectionReadarr:
		return starrURL(u.Readarr, slug)
	case SectionWebhooks:
		return hookURL(u.Webhook, slug)
	case SectionCmdhooks:
		return hookURL(u.Cmdhook, slug)
	default:
		return ""
	}
}

func starrURL[T any, P starrApp[T]](items InstanceMap[T], slug string) string {
	item := items[slug]
	if item == nil {
		return ""
	}

	return strings.TrimSpace(asStarr[T, P](item).conf().URL)
}

func hookURL(items InstanceMap[WebhookConfig], slug string) string {
	item := items[slug]
	if item == nil {
		return ""
	}

	return strings.TrimSpace(item.URL)
}

func checkSectionWrite(section ConfigSection, stored, next json.RawMessage, env map[string]string) error {
	storedVal, err := decodeGuardJSON(stored)
	if err != nil {
		return err
	}

	nextVal, err := decodeGuardJSON(normalizeGuardJSON(next))
	if err != nil {
		return err
	}

	if err := rejectAmbiguousKeys(nextVal); err != nil {
		return err
	}

	if err := checkFileRefs(section, "", storedVal, nextVal); err != nil {
		return err
	}

	return checkURLLocks(section, storedVal, nextVal, env)
}

func checkTestFileRefs(stored json.RawMessage, body configTestRequest) error {
	storedVal, err := decodeGuardJSON(stored)
	if err != nil {
		return err
	}

	slug := strings.TrimSpace(body.Slug)
	instance := mapValue(storedVal, slug)

	fields := map[string]string{
		"url":          body.URL,
		"apiKey":       body.APIKey,
		"command":      body.Command,
		"token":        body.Token,
		"templatePath": body.TemplatePath,
		"nickname":     body.Nickname,
		"channel":      body.Channel,
		"contentType":  body.ContentType,
		"template":     body.Template,
		"name":         body.Name,
	}

	for field, value := range fields {
		if err := checkOneFileRef(slug, field, mapString(instance, field), value); err != nil {
			return err
		}
	}

	for name, value := range body.Headers {
		if err := checkOneFileRef(slug, "headers."+name, headerValue(instance, name), value); err != nil {
			return err
		}
	}

	return nil
}

func checkFileRefs(section ConfigSection, path string, stored, next any) error {
	switch typed := next.(type) {
	case string:
		return checkOneFileRef(path, "", storedString(stored), typed)
	case map[string]any:
		return checkMapFileRefs(section, path, stored, typed)
	case []any:
		return checkListFileRefs(section, path, stored, typed)
	}

	return nil
}

func checkMapFileRefs(section ConfigSection, path string, stored any, next map[string]any) error {
	storedMap, _ := stored.(map[string]any)

	for key, value := range next {
		child := key
		if path != "" {
			child = path + "." + key
		}

		if locked, err := checkLockedField(section, child, key, storedMap, value); locked || err != nil {
			if err != nil {
				return err
			}

			continue
		}

		if err := checkFileRefs(section, child, mapValueFoldAny(storedMap, key), value); err != nil {
			return err
		}
	}

	return nil
}

func checkLockedField(section ConfigSection, child, key string, stored map[string]any, value any) (bool, error) {
	if section == SectionGeneral && strings.EqualFold(key, "logFile") {
		storedLog := storedString(mapValueFoldAny(stored, "logFile"))
		if fmt.Sprint(value) != storedLog && strings.TrimSpace(fmt.Sprint(value)) != "" {
			return true, fmt.Errorf("%w: logFile can only be changed by an admin", errConfigGuard)
		}

		return true, nil
	}

	if !strings.EqualFold(key, "templatePath") {
		return false, nil
	}

	next := strings.TrimSpace(fmt.Sprint(value))
	storedPath := storedString(mapValueFoldAny(stored, "templatePath"))

	if next != "" && next != strings.TrimSpace(storedPath) {
		return true, fmt.Errorf("%w: %s can only be changed by an admin", errConfigGuard, child)
	}

	return true, nil
}

func checkListFileRefs(section ConfigSection, path string, stored any, next []any) error {
	storedList, _ := stored.([]any)

	for idx, value := range next {
		var prev any
		if idx < len(storedList) {
			prev = storedList[idx]
		}

		if err := checkFileRefs(section, path+"."+strconv.Itoa(idx), prev, value); err != nil {
			return err
		}
	}

	return nil
}

func checkOneFileRef(slug, field, stored, next string) error {
	next = strings.TrimSpace(next)
	if !strings.HasPrefix(next, filePrefix) {
		if field == "templatePath" && next != "" && next != strings.TrimSpace(stored) {
			return fmt.Errorf("%w: %s templatePath can only be changed by an admin", errConfigGuard, slug)
		}

		return nil
	}

	if next == strings.TrimSpace(stored) {
		return nil
	}

	where := slug
	if field != "" {
		where = slug + " " + field
	}

	return fmt.Errorf("%w: %s filepath can only be changed by an admin", errConfigGuard, strings.TrimSpace(where))
}

func checkURLLocks(section ConfigSection, stored, next any, env map[string]string) error {
	switch section {
	case SectionSonarr, SectionRadarr, SectionLidarr, SectionReadarr, SectionWebhooks, SectionCmdhooks:
	default:
		return nil
	}

	nextMap, ok := next.(map[string]any)
	if !ok {
		return nil
	}

	storedMap, _ := stored.(map[string]any)
	prefix := envPrefixForSection(section)

	for slug, value := range nextMap {
		nextInst, _ := value.(map[string]any)
		storedInst, _ := storedMap[slug].(map[string]any)

		if !instanceLocked(prefix, slug, storedInst, env) {
			continue
		}

		if strings.TrimSpace(mapStringFold(nextInst, "url")) != strings.TrimSpace(mapStringFold(storedInst, "url")) {
			return fmt.Errorf("%w: %s url is locked while a file or env secret is set", errConfigGuard, slug)
		}
	}

	return nil
}

func instanceLocked(prefix, slug string, stored map[string]any, env map[string]string) bool {
	if containsFileRef(stored) || strings.TrimSpace(mapStringFold(stored, "templatePath")) != "" {
		return true
	}

	want := prefix + strings.ToUpper(slug) + "_"
	for key := range env {
		if strings.HasPrefix(strings.ToUpper(key), want) {
			return true
		}
	}

	return false
}

func containsFileRef(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.HasPrefix(strings.TrimSpace(typed), filePrefix)
	case map[string]any:
		for _, child := range typed {
			if containsFileRef(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, containsFileRef)
	}

	return false
}

func envPrefixForSection(section ConfigSection) string {
	switch section {
	case SectionSonarr:
		return "SONARR_"
	case SectionRadarr:
		return "RADARR_"
	case SectionLidarr:
		return "LIDARR_"
	case SectionReadarr:
		return "READARR_"
	case SectionWebhooks:
		return "WEBHOOK_"
	case SectionCmdhooks:
		return "CMDHOOK_"
	default:
		return ""
	}
}

func normalizeGuardJSON(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "[") {
		return raw
	}

	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return raw
	}

	out := make(map[string]json.RawMessage, len(list))
	for idx, item := range list {
		out[strconv.Itoa(idx)] = item
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		return raw
	}

	return encoded
}

func decodeGuardJSON(raw json.RawMessage) (any, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}

	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidJSON, err)
	}

	return value, nil
}

func mapValue(value any, key string) map[string]any {
	obj, _ := value.(map[string]any)
	if obj == nil || key == "" {
		return nil
	}

	child, _ := mapValueFoldAny(obj, key).(map[string]any)

	return child
}

func mapString(value map[string]any, key string) string {
	return mapStringFold(value, key)
}

func mapStringFold(value map[string]any, key string) string {
	text, _ := mapValueFoldAny(value, key).(string)

	return text
}

func mapValueFoldAny(value map[string]any, key string) any {
	if value == nil {
		return nil
	}

	if found, ok := value[key]; ok {
		return found
	}

	for name, found := range value {
		if strings.EqualFold(name, key) {
			return found
		}
	}

	return nil
}

func rejectAmbiguousKeys(value any) error {
	switch typed := value.(type) {
	case map[string]any:
		seen := make(map[string]string, len(typed))
		for key, child := range typed {
			fold := strings.ToLower(key)
			if prev, ok := seen[fold]; ok && prev != key {
				return fmt.Errorf("%w: ambiguous field %s", errConfigGuard, key)
			}

			seen[fold] = key

			if err := rejectAmbiguousKeys(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range typed {
			if err := rejectAmbiguousKeys(child); err != nil {
				return err
			}
		}
	}

	return nil
}

func rejectPostedFileRefs(body configTestRequest) error {
	fields := []string{
		body.URL, body.APIKey, body.Command, body.Token, body.ContentType,
		body.Template, body.TemplatePath, body.Nickname, body.Channel, body.Name,
	}
	for _, value := range fields {
		if strings.HasPrefix(strings.TrimSpace(value), filePrefix) {
			return fmt.Errorf("%w: filepath cannot be sent to a different url", errConfigGuard)
		}
	}

	if strings.TrimSpace(body.TemplatePath) != "" {
		return fmt.Errorf("%w: templatePath cannot be sent to a different url", errConfigGuard)
	}

	for _, value := range body.Headers {
		if strings.HasPrefix(strings.TrimSpace(value), filePrefix) {
			return fmt.Errorf("%w: filepath cannot be sent to a different url", errConfigGuard)
		}
	}

	return nil
}

func storedString(value any) string {
	text, _ := value.(string)

	return text
}

func headerValue(instance map[string]any, name string) string {
	headers, _ := instance["headers"].(map[string]any)

	return mapString(headers, name)
}

func folderPutError(files, expanded InstanceMap[FolderConfig], err error) error {
	msg := err.Error()
	changed := false

	for slug, folder := range files {
		if folder == nil || !strings.HasPrefix(strings.TrimSpace(folder.Path), filePrefix) {
			continue
		}

		live := expanded[slug]
		if live == nil || live.Path == "" || live.Path == folder.Path {
			continue
		}

		if strings.Contains(msg, live.Path) {
			msg = strings.ReplaceAll(msg, live.Path, slug)
			changed = true
		}
	}

	if !changed {
		return err
	}

	return fmt.Errorf("%w: %s", errFolderPath, msg)
}

func (u *Unpackerr) warnWebserverWriteRoles() {
	if u.Webserver == nil {
		return
	}

	for name, role := range u.Webserver.Roles {
		for _, perm := range role.Permissions {
			if perm == PermWriteConfig(SectionWebserver) {
				u.Printf("Role %q lists %s, which no longer grants webserver writes. Use the admin role.",
					name, perm)
			}
		}
	}
}
