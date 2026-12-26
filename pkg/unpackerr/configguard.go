package unpackerr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/Unpackerr/unpackerr/pkg/hooks"
)

var (
	errConfigGuard      = errors.New("forbidden")
	errFolderPath       = errors.New("folder path is invalid")
	errFileBackedConfig = errors.New("invalid file-backed config")
)

// guardConfigPut rejects a non-admin write that adds a file reference or
// moves a URL that still has a stored file or env secret.
func (u *Unpackerr) guardConfigPut(section ConfigSection, raw json.RawMessage) error {
	if err := rejectDuplicateJSONKeys(raw); err != nil {
		return err
	}

	u.configMu.RLock()
	stored := u.fileSectionValueLocked(section)
	env := u.envUsed
	u.configMu.RUnlock()

	next, err := decodeSectionValue(section, raw)
	if err != nil {
		return err
	}

	if err := checkTypedFileRefs(section, stored, next); err != nil {
		return err
	}

	return checkTypedURLLocks(section, stored, next, env)
}

// guardConfigTest rejects new file references. A changed URL returns
// postedOnly so the probe does not reuse stored secrets.
func (u *Unpackerr) guardConfigTest(section ConfigSection, raw json.RawMessage, body configTestRequest) (bool, error) {
	if err := rejectDuplicateJSONKeys(raw); err != nil {
		return false, err
	}

	slug := strings.TrimSpace(body.Slug)

	u.configMu.RLock()
	stored := u.fileInstanceLocked(section, slug)
	liveDest := u.liveInstanceDestLocked(section, slug)
	u.configMu.RUnlock()

	if err := checkTestFileRefs(slug, stored, body); err != nil {
		return false, err
	}

	changed, err := destinationsDiffer(section, postedTestDest(section, body), liveDest)
	if err != nil {
		return false, fmt.Errorf("%w: file reference could not be read", errConfigGuard)
	}

	if changed {
		if err := rejectPostedFileRefs(body); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

// destinationsDiffer reports whether a posted test destination resolves to a
// different place than the live instance. An empty posted value keeps live.
func destinationsDiffer(section ConfigSection, posted, live string) (bool, error) {
	posted = strings.TrimSpace(posted)
	if posted == "" {
		return false, nil
	}

	resolvedPosted, err := resolveFileRef(posted)
	if err != nil {
		return false, err
	}

	resolvedLive, err := resolveFileRef(live)
	if err != nil {
		return false, err
	}

	if section == SectionWebhooks {
		resolvedPosted = normalizedWebhookURL(resolvedPosted)
		resolvedLive = normalizedWebhookURL(resolvedLive)
	}

	return resolvedPosted != resolvedLive, nil
}

func normalizedWebhookURL(raw string) string {
	hook := hooks.Config{URL: raw}
	hooks.NormalizeNotifiarr(&hook)

	return strings.TrimSpace(hook.URL)
}

func postedTestDest(section ConfigSection, body configTestRequest) string {
	if section == SectionCmdhooks {
		return strings.TrimSpace(body.Command)
	}

	return strings.TrimSpace(body.URL)
}

func resolveFileRef(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, filePrefix) {
		return value, nil
	}

	holder := struct {
		Value string
	}{Value: value}
	if err := expandFilepaths(&holder); err != nil {
		return "", err
	}

	return strings.TrimSpace(holder.Value), nil
}

func (u *Unpackerr) fileSectionValueLocked(section ConfigSection) any {
	if u.fileConfig == nil {
		return nil
	}

	return configSectionFrom(cloneConfig(u.fileConfig), section)
}

func (u *Unpackerr) fileInstanceLocked(section ConfigSection, slug string) any {
	if slug == "" || u.fileConfig == nil {
		return nil
	}

	return sectionInstance(u.fileConfig, section, slug)
}

func (u *Unpackerr) liveInstanceDestLocked(section ConfigSection, slug string) string {
	if slug == "" {
		return ""
	}

	inst := sectionInstance(u.Config, section, slug)
	if section == SectionCmdhooks {
		return strings.TrimSpace(storedFieldString(inst, "command"))
	}

	return fileInstanceURL(inst)
}

func sectionInstance(cfg *Config, section ConfigSection, slug string) any {
	if cfg == nil {
		return nil
	}

	switch section {
	case SectionSonarr:
		return cfg.Sonarr[slug]
	case SectionRadarr:
		return cfg.Radarr[slug]
	case SectionLidarr:
		return cfg.Lidarr[slug]
	case SectionReadarr:
		return cfg.Readarr[slug]
	case SectionWebhooks:
		return cfg.Webhook[slug]
	case SectionCmdhooks:
		return cfg.Cmdhook[slug]
	default:
		return nil
	}
}

func fileInstanceURL(instance any) string {
	switch typed := instance.(type) {
	case *SonarrConfig:
		return starrFileURL(typed)
	case *RadarrConfig:
		return starrFileURL(typed)
	case *LidarrConfig:
		return starrFileURL(typed)
	case *ReadarrConfig:
		return starrFileURL(typed)
	case *WebhookConfig:
		if typed == nil {
			return ""
		}

		return strings.TrimSpace(typed.URL)
	default:
		return ""
	}
}

func starrFileURL[T any, P starrApp[T]](item *T) string {
	if item == nil {
		return ""
	}

	return strings.TrimSpace(asStarr[T, P](item).conf().URL)
}

func decodeSectionValue(section ConfigSection, raw json.RawMessage) (any, error) {
	switch section {
	case SectionGeneral:
		var next generalConfig
		if err := unmarshalObject(raw, &next); err != nil {
			return nil, err
		}

		return next, nil
	case SectionSonarr:
		return decodeInstances[SonarrConfig](raw)
	case SectionRadarr:
		return decodeInstances[RadarrConfig](raw)
	case SectionLidarr:
		return decodeInstances[LidarrConfig](raw)
	case SectionReadarr:
		return decodeInstances[ReadarrConfig](raw)
	case SectionFolders:
		var next foldersConfigAPI
		if err := unmarshalObject(raw, &next); err != nil {
			return nil, err
		}

		return next, nil
	case SectionHooks:
		var next HooksConfig
		if err := unmarshalStrict(raw, &next); err != nil {
			return nil, err
		}

		return next, nil
	case SectionWebhooks, SectionCmdhooks:
		return decodeInstances[WebhookConfig](raw)
	default:
		return struct{}{}, nil
	}
}

func decodeInstances[T any](raw json.RawMessage) (InstanceMap[T], error) {
	var list InstanceMap[T]
	if err := unmarshalInstances(raw, &list); err != nil {
		return nil, err
	}

	return list, nil
}

func checkTypedFileRefs(section ConfigSection, stored, next any) error {
	return walkFileRefs(section, "", "", stored, next)
}

func walkFileRefs(section ConfigSection, path, field string, stored, next any) error {
	nextVal := reflect.ValueOf(next)
	if !nextVal.IsValid() {
		return nil
	}

	for nextVal.Kind() == reflect.Pointer {
		if nextVal.IsNil() {
			return nil
		}

		nextVal = nextVal.Elem()
	}

	storedVal := reflect.ValueOf(stored)
	for storedVal.IsValid() && storedVal.Kind() == reflect.Pointer {
		if storedVal.IsNil() {
			storedVal = reflect.Value{}
			break
		}

		storedVal = storedVal.Elem()
	}

	switch nextVal.Kind() {
	case reflect.String:
		return checkTypedString(section, path, field, storedStringValue(storedVal), nextVal.String())
	case reflect.Struct:
		return walkStructFileRefs(section, path, storedVal, nextVal)
	case reflect.Map:
		return walkMapFileRefs(section, path, storedVal, nextVal)
	case reflect.Slice, reflect.Array:
		return walkSliceFileRefs(section, path, storedVal, nextVal)
	default:
		return nil
	}
}

func walkStructFileRefs(section ConfigSection, path string, stored, next reflect.Value) error {
	typ := next.Type()
	for idx := range typ.NumField() {
		field := typ.Field(idx)
		if field.PkgPath != "" || jsonFieldName(field) == "-" {
			continue
		}

		child := jsonFieldName(field)
		if path != "" {
			child = path + "." + child
		}

		var storedField reflect.Value
		if stored.IsValid() && stored.Kind() == reflect.Struct && idx < stored.NumField() {
			storedField = stored.Field(idx)
		}

		if err := walkFileRefs(section, child, jsonFieldName(field),
			valueInterface(storedField), valueInterface(next.Field(idx))); err != nil {
			return err
		}
	}

	return nil
}

func walkMapFileRefs(section ConfigSection, path string, stored, next reflect.Value) error {
	for _, key := range next.MapKeys() {
		name := fmt.Sprint(key.Interface())

		child := name
		if path != "" {
			child = path + "." + name
		}

		var storedChild any

		if stored.IsValid() && stored.Kind() == reflect.Map {
			if found := stored.MapIndex(key); found.IsValid() {
				storedChild = valueInterface(found)
			}
		}

		if err := walkFileRefs(section, child, "", storedChild, valueInterface(next.MapIndex(key))); err != nil {
			return err
		}
	}

	return nil
}

func walkSliceFileRefs(section ConfigSection, path string, stored, next reflect.Value) error {
	for idx := range next.Len() {
		var storedChild any
		if stored.IsValid() && (stored.Kind() == reflect.Slice || stored.Kind() == reflect.Array) && idx < stored.Len() {
			storedChild = valueInterface(stored.Index(idx))
		}

		child := fmt.Sprintf("%s.%d", path, idx)
		if err := walkFileRefs(section, child, "", storedChild, valueInterface(next.Index(idx))); err != nil {
			return err
		}
	}

	return nil
}

func checkTypedString(section ConfigSection, path, field, stored, next string) error {
	next = strings.TrimSpace(next)

	if section == SectionGeneral && field == "logFile" && next != "" && next != strings.TrimSpace(stored) {
		return fmt.Errorf("%w: logFile can only be changed by an admin", errConfigGuard)
	}

	if field == "templatePath" && next != "" && next != strings.TrimSpace(stored) {
		return fmt.Errorf("%w: %s can only be changed by an admin", errConfigGuard, path)
	}

	if !strings.HasPrefix(next, filePrefix) || next == strings.TrimSpace(stored) {
		return nil
	}

	return fmt.Errorf("%w: %s filepath can only be changed by an admin", errConfigGuard, path)
}

func checkTypedURLLocks(section ConfigSection, stored, next any, env map[string]string) error {
	nextMap := reflect.ValueOf(next)
	if !nextMap.IsValid() || nextMap.Kind() != reflect.Map {
		return nil
	}

	storedMap := reflect.ValueOf(stored)

	prefix := envPrefixForSection(section)
	if prefix == "" {
		return nil
	}

	for _, key := range nextMap.MapKeys() {
		slug := fmt.Sprint(key.Interface())
		nextInst := valueInterface(nextMap.MapIndex(key))

		var storedInst any

		if storedMap.IsValid() && storedMap.Kind() == reflect.Map {
			if found := storedMap.MapIndex(key); found.IsValid() {
				storedInst = valueInterface(found)
			}
		}

		if !typedInstanceLocked(prefix, slug, storedInst, env) {
			continue
		}

		if hookOrStarrURL(nextInst) != hookOrStarrURL(storedInst) {
			return fmt.Errorf("%w: %s url is locked while a file or env secret is set", errConfigGuard, slug)
		}
	}

	return nil
}

func hookOrStarrURL(instance any) string {
	if url := fileInstanceURL(instance); url != "" {
		return url
	}

	value := reflect.ValueOf(instance)
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}

		value = value.Elem()
	}

	if !value.IsValid() || value.Kind() != reflect.Struct {
		return ""
	}

	field := value.FieldByName("URL")
	if field.IsValid() && field.Kind() == reflect.String {
		return strings.TrimSpace(field.String())
	}

	return ""
}

func typedInstanceLocked(prefix, slug string, stored any, env map[string]string) bool {
	if typedContainsFileRef(stored) || typedTemplatePath(stored) != "" {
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

func typedContainsFileRef(value any) bool {
	found := false
	_ = walkStrings(value, func(text string) {
		if strings.HasPrefix(strings.TrimSpace(text), filePrefix) {
			found = true
		}
	})

	return found
}

func typedTemplatePath(value any) string {
	switch typed := value.(type) {
	case *WebhookConfig:
		if typed == nil {
			return ""
		}

		return strings.TrimSpace(typed.TmplPath)
	case WebhookConfig:
		return strings.TrimSpace(typed.TmplPath)
	default:
		return ""
	}
}

func checkTestFileRefs(slug string, stored any, body configTestRequest) error {
	fields := map[string]string{
		"url": body.URL, "apiKey": body.APIKey, "command": body.Command, "token": body.Token,
		"templatePath": body.TemplatePath, "nickname": body.Nickname, "channel": body.Channel,
		"contentType": body.ContentType, "template": body.Template, "name": body.Name,
	}

	for field, value := range fields {
		if err := checkTypedString("", slug+"."+field, field, storedFieldString(stored, field), value); err != nil {
			return err
		}
	}

	for name, value := range body.Headers {
		if err := checkTypedString("", slug+".headers."+name, "", storedHeader(stored, name), value); err != nil {
			return err
		}
	}

	return nil
}

func rejectPostedFileRefs(body configTestRequest) error {
	leaked := false
	_ = walkStrings(body, func(text string) {
		if strings.HasPrefix(strings.TrimSpace(text), filePrefix) {
			leaked = true
		}
	})

	if leaked || strings.TrimSpace(body.TemplatePath) != "" {
		return fmt.Errorf("%w: file references cannot be sent to a different url", errConfigGuard)
	}

	return nil
}

func storedFieldString(stored any, jsonName string) string {
	return structFieldString(reflect.ValueOf(stored), jsonName)
}

func structFieldString(value reflect.Value, jsonName string) string {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}

		value = value.Elem()
	}

	if !value.IsValid() || value.Kind() != reflect.Struct {
		return ""
	}

	typ := value.Type()
	for idx := range typ.NumField() {
		field := typ.Field(idx)
		if field.PkgPath != "" {
			continue
		}

		if jsonFieldName(field) == jsonName {
			return storedStringValue(value.Field(idx))
		}

		if field.Anonymous {
			if found := structFieldString(value.Field(idx), jsonName); found != "" {
				return found
			}
		}
	}

	return ""
}

func storedHeader(stored any, name string) string {
	value := reflect.ValueOf(stored)
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}

		value = value.Elem()
	}

	if !value.IsValid() || value.Kind() != reflect.Struct {
		return ""
	}

	headers := value.FieldByName("Headers")
	if !headers.IsValid() || headers.Kind() != reflect.Map {
		return ""
	}

	item := headers.MapIndex(reflect.ValueOf(name))
	if !item.IsValid() {
		return ""
	}

	return item.String()
}

func folderPutError(files InstanceMap[FolderConfig], err error) error {
	for _, folder := range files {
		if folder != nil && typedContainsFileRef(folder) {
			return errFolderPath
		}
	}

	return err
}

func putErrorIfFileRefs(files any, err error) error {
	if err == nil || !typedContainsFileRef(files) {
		return err
	}

	return errFileBackedConfig
}

func rejectDuplicateJSONKeys(raw json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	return scanJSONKeys(decoder)
}

func scanJSONKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("%w: %w", errInvalidJSON, err)
	}

	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}

	switch delim {
	case '{':
		seen := map[string]struct{}{}

		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return fmt.Errorf("%w: %w", errInvalidJSON, err)
			}

			key, _ := keyToken.(string)
			if _, exists := seen[key]; exists {
				return fmt.Errorf("%w: duplicate field %s", errConfigGuard, key)
			}

			seen[key] = struct{}{}

			if err := scanJSONKeys(decoder); err != nil {
				return err
			}
		}

		_, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("%w: %w", errInvalidJSON, err)
		}
	case '[':
		for decoder.More() {
			if err := scanJSONKeys(decoder); err != nil {
				return err
			}
		}

		_, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("%w: %w", errInvalidJSON, err)
		}
	}

	return nil
}

func jsonFieldName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	if name == "" {
		return field.Name
	}

	return name
}

func storedStringValue(value reflect.Value) string {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}

		value = value.Elem()
	}

	if value.IsValid() && value.Kind() == reflect.String {
		return value.String()
	}

	return ""
}

func valueInterface(value reflect.Value) any {
	if !value.IsValid() || !value.CanInterface() {
		return nil
	}

	return value.Interface()
}

func walkStrings(value any, visit func(string)) error {
	return walkNamedStrings(value, "", visit)
}

func walkNamedStrings(value any, want string, visit func(string)) error {
	current := reflect.ValueOf(value)
	return walkNamedStringValue(current, "", want, visit)
}

func walkNamedStringValue(value reflect.Value, path, want string, visit func(string)) error {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}

		value = value.Elem()
	}

	if !value.IsValid() {
		return nil
	}

	switch value.Kind() {
	case reflect.String:
		if want == "" || path == want || strings.HasSuffix(path, "."+want) {
			visit(value.String())
		}
	case reflect.Struct:
		return walkNamedStructStrings(value, path, want, visit)
	case reflect.Map:
		return walkNamedMapStrings(value, path, want, visit)
	case reflect.Slice, reflect.Array:
		return walkNamedSliceStrings(value, path, want, visit)
	}

	return nil
}

func walkNamedStructStrings(value reflect.Value, path, want string, visit func(string)) error {
	for idx := range value.NumField() {
		field := value.Type().Field(idx)
		if field.PkgPath != "" || jsonFieldName(field) == "-" {
			continue
		}

		child := jsonFieldName(field)
		if path != "" {
			child = path + "." + child
		}

		if err := walkNamedStringValue(value.Field(idx), child, want, visit); err != nil {
			return err
		}
	}

	return nil
}

func walkNamedMapStrings(value reflect.Value, path, want string, visit func(string)) error {
	for _, key := range value.MapKeys() {
		child := fmt.Sprint(key.Interface())
		if path != "" {
			child = path + "." + child
		}

		if err := walkNamedStringValue(value.MapIndex(key), child, want, visit); err != nil {
			return err
		}
	}

	return nil
}

func walkNamedSliceStrings(value reflect.Value, path, want string, visit func(string)) error {
	for idx := range value.Len() {
		if err := walkNamedStringValue(value.Index(idx), path, want, visit); err != nil {
			return err
		}
	}

	return nil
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
