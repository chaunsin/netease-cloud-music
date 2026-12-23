// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	redactedValue               = "[REDACTED]"
	unsafeBodyPlaceholderReason = "body omitted: unable to safely redact unstructured data"
	unsafeTextPlaceholder       = "[REDACTED UNSTRUCTURED TEXT]"
	maxJSONDisplayDepth         = 64
	defaultJSONDisplayLimit     = 1 << 20
	maxNestedJSONDisplayBytes   = 4 << 10
)

var (
	errJSONDisplayLimit = errors.New("formatted JSON exceeds the display limit")
	errJSONDepth        = errors.New("JSON nesting exceeds the display depth limit")
	errJSONInputLimit   = errors.New("JSON input exceeds the display limit")

	sensitiveTextKey = `(?:authorization|proxy[-_ ]?authorization|cookie|set[-_ ]?cookie|password|passwd|pwd|credential|credentials|secret|signature|music(?:[_-]?(?:r[_-]?)?[ua]|[_-]?a[_-]?t)|phone|phone[_-]?number|cellphone|mobile|email|imei|imsi|device[-_ ]?(?:id|identifier)|captcha|verification[-_ ]?code|sms[-_ ]?code|[a-z0-9_.-]*(?:token|csrf|secret|access[-_]?key|api[-_.]?key|session[-_]?(?:id|key)|ssid|sskey)[a-z0-9_.-]*)`
	sensitiveLine    = regexp.MustCompile(`(?im)^(\s*` + sensitiveTextKey + `\s*:\s*).*$`)
	sensitiveInline  = regexp.MustCompile(`(?i)\b(` + sensitiveTextKey + `)\b(\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&;,]+)`)
	textKeyValue     = regexp.MustCompile(`(?i)\b([a-z0-9_.-]+)(\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&;,]+)`)
	diagnosticURL    = regexp.MustCompile(`(?i)https?://\S+`)
)

type jsonDisplayMeta struct {
	requestEncrypted bool
	rootURL          string
}

type limitedDisplayBuffer struct {
	buffer bytes.Buffer
	limit  int64
}

func newLimitedDisplayBuffer(limit int64, initialSize int) (*limitedDisplayBuffer, error) {
	if limit <= 0 {
		return nil, errJSONDisplayLimit
	}

	buffer := &limitedDisplayBuffer{limit: limit}
	if initialSize > 0 {
		if int64(initialSize) > limit {
			initialSize = int(limit)
		}

		buffer.buffer.Grow(initialSize)
	}
	return buffer, nil
}

func (b *limitedDisplayBuffer) writeString(value string) error {
	if int64(len(value)) > b.limit-int64(b.buffer.Len()) {
		return errJSONDisplayLimit
	}

	b.buffer.WriteString(value)
	return nil
}

func (b *limitedDisplayBuffer) writeByte(value byte) error {
	if int64(b.buffer.Len()) >= b.limit {
		return errJSONDisplayLimit
	}

	b.buffer.WriteByte(value)
	return nil
}

func redactHeaders(header http.Header, showSensitive bool) http.Header {
	redacted := make(http.Header, len(header))
	for key, values := range header {
		copied := append([]string(nil), values...)

		if !showSensitive {
			isSensitive := sensitiveKey(key)
			for i := range copied {
				if isSensitive {
					copied[i] = redactedValue
				} else {
					copied[i] = redactJSONString(copied[i], false)
				}
			}
		}

		redacted[key] = copied
	}
	return redacted
}

func redactURL(u *url.URL, showSensitive bool) string {
	if u == nil {
		return ""
	}

	copyURL := *u
	if !showSensitive {
		xeapi := classifyProtocol(copyURL.Path) == protocolXEAPI
		if copyURL.User != nil {
			copyURL.User = url.User(redactedValue)
		}

		if redactedPath := string(redactText([]byte(copyURL.Path), false)); redactedPath != copyURL.Path {
			copyURL.Path = redactedPath
			copyURL.RawPath = ""
		}

		if redactedFragment := string(redactText([]byte(copyURL.Fragment), false)); redactedFragment != copyURL.Fragment {
			copyURL.Fragment = redactedFragment
			copyURL.RawFragment = ""
		}

		query := parseQueryForCapture(copyURL.RawQuery).display
		for key, entries := range query {
			for i, entry := range entries {
				if sensitiveKey(key) || (xeapi && strings.EqualFold(key, "R")) {
					entries[i] = redactedValue
					continue
				}

				entries[i] = redactJSONString(entry, false)
			}
		}

		copyURL.RawQuery = query.Encode()
	}
	return copyURL.String()
}

type queryCapture struct {
	parsed            url.Values
	display           url.Values
	parseErr          error
	responseEncrypted bool
}

// parseQueryForCapture keeps synthetic placeholders out of protocol parsing.
func parseQueryForCapture(rawQuery string) queryCapture {
	if rawQuery == "" {
		return queryCapture{parsed: make(url.Values), display: make(url.Values)}
	}

	parsed, err := url.ParseQuery(rawQuery)

	capture := queryCapture{
		parsed:            parsed,
		parseErr:          err,
		responseEncrypted: valuesRequestEncrypted(parsed),
	}
	if err == nil {
		capture.display = redactUnsafeValueKeys(cloneURLValues(parsed))
		return capture
	}

	// Go 1.26 does not expose a sentinel for its pre-parse parameter limit.
	if err.Error() == "number of URL query parameters exceeded limit" {
		// Keep a valid encryption hint without bypassing whole-query rejection.
		for field := range strings.SplitSeq(rawQuery, "&") {
			if field == "" || strings.Contains(field, ";") {
				continue
			}

			rawKey, rawValue, _ := strings.Cut(field, "=")
			key, keyErr := url.QueryUnescape(rawKey)

			value, valueErr := url.QueryUnescape(rawValue)
			if keyErr == nil && valueErr == nil && isResponseEncryptedHint(key, value) {
				capture.responseEncrypted = true
				break
			}
		}

		capture.display = url.Values{redactedValue: {redactedValue}}
		return capture
	}

	// Partial url.ParseQuery errors skip only malformed fields; rebuild the display
	// copy field by field so unparseable values never keep their raw text.
	capture.display = make(url.Values)
	unsafeKey := false

	for field := range strings.SplitSeq(rawQuery, "&") {
		if field == "" {
			continue
		}

		rawKey, rawValue, _ := strings.Cut(field, "=")
		key, keyErr := url.QueryUnescape(rawKey)
		value, valueErr := url.QueryUnescape(rawValue)

		if strings.Contains(field, ";") || keyErr != nil || valueErr != nil {
			if keyErr != nil || !utf8.ValidString(key) {
				key = redactedValue
				unsafeKey = true
			}

			capture.display.Add(key, redactedValue)
			continue
		}

		if isResponseEncryptedHint(key, value) {
			capture.responseEncrypted = true
		}

		if !utf8.ValidString(key) {
			capture.display.Add(redactedValue, redactedValue)

			unsafeKey = true
		} else {
			capture.display.Add(key, value)
		}
	}

	// Redact values colliding with the placeholder key so they cannot stay visible.
	if unsafeKey {
		for i := range capture.display[redactedValue] {
			capture.display[redactedValue][i] = redactedValue
		}
	}
	return capture
}

func cloneURLValues(values url.Values) url.Values {
	cloned := make(url.Values, len(values))
	for key, entries := range values {
		cloned[key] = append([]string(nil), entries...)
	}
	return cloned
}

func redactUnsafeValueKeys(values url.Values) url.Values {
	unsafeEntries := 0

	for key, entries := range values {
		if !utf8.ValidString(key) {
			unsafeEntries += max(len(entries), 1)
		}
	}

	if unsafeEntries == 0 {
		return values
	}

	redacted := make(url.Values, len(values))
	for key, entries := range values {
		if !utf8.ValidString(key) {
			continue
		}

		if key == redactedValue {
			unsafeEntries += max(len(entries), 1)
			continue
		}

		redacted[key] = entries
	}

	redactedEntries := make([]string, unsafeEntries)
	for i := range redactedEntries {
		redactedEntries[i] = redactedValue
	}

	redacted[redactedValue] = redactedEntries
	return redacted
}

// formatJSONLimited streams JSON tokens into a bounded output buffer. It never
// creates a full pretty-printed copy before enforcing the configured limit.
func formatJSONLimited(data []byte, showSensitive bool, limit int64) ([]byte, jsonDisplayMeta, error) {
	if limit <= 0 || int64(len(data)) > limit {
		return nil, jsonDisplayMeta{}, errJSONInputLimit
	}

	if !utf8.Valid(data) {
		return nil, jsonDisplayMeta{}, errors.New("JSON input is not valid UTF-8")
	}

	if err := validateJSONDepth(data); err != nil {
		return nil, jsonDisplayMeta{}, err
	}

	output, err := newLimitedDisplayBuffer(limit, len(data))
	if err != nil {
		return nil, jsonDisplayMeta{}, err
	}

	formatter := jsonDisplayFormatter{
		decoder:       json.NewDecoder(bytes.NewReader(data)),
		output:        output,
		showSensitive: showSensitive,
	}
	formatter.decoder.UseNumber()

	if err := formatter.writeValue("", 0, false); err != nil {
		return nil, jsonDisplayMeta{}, err
	}

	if _, err := formatter.decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, jsonDisplayMeta{}, errors.New("multiple JSON values")
		}
		return nil, jsonDisplayMeta{}, err
	}
	return output.buffer.Bytes(), formatter.meta, nil
}

func validateJSONDepth(data []byte) error {
	depth := 0
	inString := false
	escaped := false

	for _, value := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}

			switch value {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}

		switch value {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > maxJSONDisplayDepth {
				return errJSONDepth
			}
		case '}', ']':
			depth--
		}
	}
	return nil
}

func decodeJSON(data []byte) (any, error) {
	if err := validateJSONDepth(data); err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("multiple JSON values")
		}
		return nil, err
	}
	return value, nil
}

func formatValuesForDisplay(values url.Values, showSensitive bool, limit int64) ([]byte, jsonDisplayMeta, error) {
	output, err := newLimitedDisplayBuffer(limit, 0)
	if err != nil {
		return nil, jsonDisplayMeta{}, err
	}

	if !showSensitive {
		values = redactUnsafeValueKeys(values)
	}

	formatter := valuesDisplayFormatter{
		output:        output,
		showSensitive: showSensitive,
	}
	if err := formatter.writeValues(values); err != nil {
		return nil, jsonDisplayMeta{}, err
	}
	return output.buffer.Bytes(), formatter.meta, nil
}

// valuesDisplayFormatter keeps form and query formatting bounded without first
// materializing a second, potentially much larger JSON representation.
type valuesDisplayFormatter struct {
	output        *limitedDisplayBuffer
	showSensitive bool
	meta          jsonDisplayMeta
}

func (f *valuesDisplayFormatter) writeValues(values url.Values) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	if err := f.output.writeByte('{'); err != nil {
		return err
	}

	for i, key := range keys {
		if i == 0 {
			if err := f.output.writeByte('\n'); err != nil {
				return err
			}
		} else if err := f.output.writeString(",\n"); err != nil {
			return err
		}

		if err := f.writeIndent(1); err != nil {
			return err
		}

		if err := writeJSONString(f.output, strings.ToValidUTF8(key, "\uFFFD")); err != nil {
			return err
		}

		if err := f.output.writeString(": "); err != nil {
			return err
		}

		if err := f.writeEntries(key, values[key], 1); err != nil {
			return err
		}
	}

	if len(keys) > 0 {
		if err := f.output.writeByte('\n'); err != nil {
			return err
		}
	}
	return f.output.writeByte('}')
}

func (f *valuesDisplayFormatter) writeEntries(key string, entries []string, depth int) error {
	if !f.showSensitive && sensitiveKey(key) {
		return writeJSONString(f.output, redactedValue)
	}

	for _, entry := range entries {
		if isResponseEncryptedHint(key, entry) {
			f.meta.requestEncrypted = true
			break
		}
	}

	switch len(entries) {
	case 0:
		return f.output.writeString("[]")
	case 1:
		if strings.EqualFold(key, "url") {
			f.meta.rootURL = entries[0]
		}
		return f.writeString(entries[0])
	default:
		return f.writeArray(entries, depth)
	}
}

func (f *valuesDisplayFormatter) writeArray(entries []string, depth int) error {
	if err := f.output.writeByte('['); err != nil {
		return err
	}

	for i, entry := range entries {
		if i == 0 {
			if err := f.output.writeByte('\n'); err != nil {
				return err
			}
		} else if err := f.output.writeString(",\n"); err != nil {
			return err
		}

		if err := f.writeIndent(depth + 1); err != nil {
			return err
		}

		if err := f.writeString(entry); err != nil {
			return err
		}
	}

	if err := f.output.writeByte('\n'); err != nil {
		return err
	}

	if err := f.writeIndent(depth); err != nil {
		return err
	}
	return f.output.writeByte(']')
}

func (f *valuesDisplayFormatter) writeString(value string) error {
	if f.showSensitive && !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, "\uFFFD")
	}

	redacted, nestedMeta := redactJSONStringWithMeta(value, f.showSensitive)
	f.meta.requestEncrypted = f.meta.requestEncrypted || nestedMeta.requestEncrypted
	return writeJSONString(f.output, redacted)
}

func (f *valuesDisplayFormatter) writeIndent(depth int) error {
	return f.output.writeString(strings.Repeat("  ", depth))
}

type jsonDisplayFormatter struct {
	decoder       *json.Decoder
	output        *limitedDisplayBuffer
	showSensitive bool
	meta          jsonDisplayMeta
}

func (f *jsonDisplayFormatter) writeValue(key string, depth int, rootURL bool) error {
	if depth > maxJSONDisplayDepth {
		return errJSONDepth
	}

	token, err := f.decoder.Token()
	if err != nil {
		return err
	}

	if !f.showSensitive && key != "" && sensitiveKey(key) {
		if err := f.discardValue(token, depth); err != nil {
			return err
		}
		return writeJSONString(f.output, redactedValue)
	}

	if isResponseEncryptedHint(key, token) {
		f.meta.requestEncrypted = true
	}

	if rootURL {
		if text, ok := token.(string); ok {
			f.meta.rootURL = text
		}
	}

	switch typed := token.(type) {
	case json.Delim:
		switch typed {
		case '{':
			return f.writeObject(depth)
		case '[':
			return f.writeArray(depth)
		default:
			return errors.New("unexpected JSON delimiter")
		}
	case string:
		redacted, nestedMeta := redactJSONStringWithMeta(typed, f.showSensitive)
		f.meta.requestEncrypted = f.meta.requestEncrypted || nestedMeta.requestEncrypted
		return writeJSONString(f.output, redacted)
	case json.Number:
		return f.output.writeString(typed.String())
	case bool:
		if typed {
			return f.output.writeString("true")
		}
		return f.output.writeString("false")
	case nil:
		return f.output.writeString("null")
	default:
		return fmt.Errorf("unsupported JSON token %T", token)
	}
}

func (f *jsonDisplayFormatter) writeObject(depth int) error {
	if err := f.output.writeByte('{'); err != nil {
		return err
	}

	first := true

	for f.decoder.More() {
		keyToken, err := f.decoder.Token()
		if err != nil {
			return err
		}

		key, ok := keyToken.(string)
		if !ok {
			return errors.New("JSON object key is not a string")
		}

		if !first {
			if err := f.output.writeString(",\n"); err != nil {
				return err
			}
		} else {
			if err := f.output.writeByte('\n'); err != nil {
				return err
			}
		}

		if err := f.writeIndent(depth + 1); err != nil {
			return err
		}

		if err := writeJSONString(f.output, key); err != nil {
			return err
		}

		if err := f.output.writeString(": "); err != nil {
			return err
		}

		if err := f.writeValue(key, depth+1, depth == 0 && strings.EqualFold(key, "url")); err != nil {
			return err
		}

		first = false
	}

	end, err := f.decoder.Token()
	if err != nil {
		return err
	}

	if end != json.Delim('}') {
		return errors.New("JSON object is not terminated")
	}

	if !first {
		if err := f.output.writeByte('\n'); err != nil {
			return err
		}

		if err := f.writeIndent(depth); err != nil {
			return err
		}
	}
	return f.output.writeByte('}')
}

func (f *jsonDisplayFormatter) writeArray(depth int) error {
	if err := f.output.writeByte('['); err != nil {
		return err
	}

	first := true
	for f.decoder.More() {
		if !first {
			if err := f.output.writeString(",\n"); err != nil {
				return err
			}
		} else {
			if err := f.output.writeByte('\n'); err != nil {
				return err
			}
		}

		if err := f.writeIndent(depth + 1); err != nil {
			return err
		}

		if err := f.writeValue("", depth+1, false); err != nil {
			return err
		}

		first = false
	}

	end, err := f.decoder.Token()
	if err != nil {
		return err
	}

	if end != json.Delim(']') {
		return errors.New("JSON array is not terminated")
	}

	if !first {
		if err := f.output.writeByte('\n'); err != nil {
			return err
		}

		if err := f.writeIndent(depth); err != nil {
			return err
		}
	}
	return f.output.writeByte(']')
}

func (f *jsonDisplayFormatter) discardValue(token json.Token, depth int) error {
	if depth > maxJSONDisplayDepth {
		return errJSONDepth
	}

	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}

	switch delimiter {
	case '{':
		for f.decoder.More() {
			if _, err := f.decoder.Token(); err != nil {
				return err
			}

			child, err := f.decoder.Token()
			if err != nil {
				return err
			}

			if err := f.discardValue(child, depth+1); err != nil {
				return err
			}
		}

		end, err := f.decoder.Token()
		if err != nil {
			return err
		}

		if end != json.Delim('}') {
			return errors.New("JSON object is not terminated")
		}
	case '[':
		for f.decoder.More() {
			child, err := f.decoder.Token()
			if err != nil {
				return err
			}

			if err := f.discardValue(child, depth+1); err != nil {
				return err
			}
		}

		end, err := f.decoder.Token()
		if err != nil {
			return err
		}

		if end != json.Delim(']') {
			return errors.New("JSON array is not terminated")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

func (f *jsonDisplayFormatter) writeIndent(depth int) error {
	return f.output.writeString(strings.Repeat("  ", depth))
}

func writeJSONString(output *limitedDisplayBuffer, value string) error {
	if err := output.writeByte('"'); err != nil {
		return err
	}

	start := 0

	for index, runeValue := range value {
		var escaped string

		switch runeValue {
		case '\\':
			escaped = `\\`
		case '"':
			escaped = `\"`
		case '\b':
			escaped = `\b`
		case '\f':
			escaped = `\f`
		case '\n':
			escaped = `\n`
		case '\r':
			escaped = `\r`
		case '\t':
			escaped = `\t`
		default:
			if runeValue < 0x20 {
				escaped = fmt.Sprintf(`\u%04x`, runeValue)
			}
		}

		if escaped == "" {
			continue
		}

		if err := output.writeString(value[start:index]); err != nil {
			return err
		}

		if err := output.writeString(escaped); err != nil {
			return err
		}

		start = index + utf8.RuneLen(runeValue)
	}

	if err := output.writeString(value[start:]); err != nil {
		return err
	}
	return output.writeByte('"')
}

func redactJSONString(value string, showSensitive bool) string {
	redacted, _ := redactJSONStringWithMeta(value, showSensitive)
	return redacted
}

func redactJSONStringWithMeta(value string, showSensitive bool) (string, jsonDisplayMeta) {
	if showSensitive {
		trimmed := strings.TrimSpace(value)
		if len(trimmed) >= 1 && len(trimmed) <= maxNestedJSONDisplayBytes && (trimmed[0] == '{' || trimmed[0] == '[') {
			if _, meta, err := formatJSONLimited([]byte(trimmed), true, maxNestedJSONDisplayBytes); err == nil {
				return value, meta
			}
		}
		return value, jsonDisplayMeta{}
	}

	if value == redactedValue {
		return value, jsonDisplayMeta{}
	}

	if !utf8.ValidString(value) {
		return unsafeTextPlaceholder, jsonDisplayMeta{}
	}

	trimmed := strings.TrimSpace(value)
	if len(trimmed) >= 1 && (trimmed[0] == '{' || trimmed[0] == '[') {
		// Nested JSON strings are common in NetEase request fields. Parse only a
		// small bounded copy; malformed, deep, or large nested values fail closed.
		if len(trimmed) > maxNestedJSONDisplayBytes {
			return unsafeTextPlaceholder, jsonDisplayMeta{}
		}

		formatted, meta, err := formatJSONLimited([]byte(trimmed), false, maxNestedJSONDisplayBytes)
		if err != nil {
			return unsafeTextPlaceholder, jsonDisplayMeta{}
		}

		before, after, ok := strings.Cut(value, trimmed)
		if !ok {
			return string(formatted), meta
		}
		return before + string(formatted) + after, meta
	}

	if strings.ContainsAny(trimmed, "?@#") || strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return unsafeTextPlaceholder, jsonDisplayMeta{}
		}

		if parsed.RawQuery != "" || parsed.User != nil || parsed.Fragment != "" || parsed.IsAbs() {
			redacted := redactURL(parsed, false)

			before, after, ok := strings.Cut(value, trimmed)
			if !ok {
				return redacted, jsonDisplayMeta{}
			}
			return before + redacted + after, jsonDisplayMeta{}
		}
	}
	return string(redactText([]byte(value), false)), jsonDisplayMeta{}
}

func redactText(value []byte, showSensitive bool) []byte {
	if showSensitive || len(value) == 0 {
		return append([]byte(nil), value...)
	}

	if !utf8.Valid(value) {
		return []byte(unsafeTextPlaceholder)
	}

	// Inline unquoted values stop at whitespace or '&', ';', ',' delimiters so adjacent
	// fields on the same line are not swallowed; unstructured bodies do not use this
	// path and fail closed to a placeholder in formatBody instead.
	redacted := sensitiveLine.ReplaceAll(value, []byte(`${1}`+redactedValue))
	redacted = sensitiveInline.ReplaceAll(redacted, []byte(`${1}${2}`+redactedValue))
	redacted = textKeyValue.ReplaceAllFunc(redacted, func(match []byte) []byte {
		indices := textKeyValue.FindSubmatchIndex(match)
		if len(indices) < 6 || !sensitiveKey(string(match[indices[2]:indices[3]])) {
			return match
		}

		result := append([]byte(nil), match[:indices[5]]...)
		return append(result, redactedValue...)
	})
	return redacted
}

func redactDiagnostic(value []byte, showSensitive bool) []byte {
	if showSensitive || len(value) == 0 {
		return append([]byte(nil), value...)
	}

	if !utf8.Valid(value) {
		return []byte(unsafeTextPlaceholder)
	}

	redacted := diagnosticURL.ReplaceAllFunc(value, func(match []byte) []byte {
		parsed, err := url.Parse(string(match))
		if err != nil {
			return []byte(unsafeTextPlaceholder)
		}
		return []byte(redactURL(parsed, false))
	})
	return redactText(redacted, false)
}

func safeBodyPlaceholder(limit int64, reason string) []byte {
	if limit <= 0 {
		return []byte{}
	}

	value := []byte("<" + reason + ">")
	if int64(len(value)) <= limit {
		return value
	}
	return append([]byte(nil), value[:limit]...)
}

// escapeLogField keeps values written in one-line metadata fields from
// introducing fake records or terminal control sequences.
func escapeLogField(value string) string {
	var buffer strings.Builder
	buffer.Grow(len(value))

	for value != "" {
		runeValue, size := utf8.DecodeRuneInString(value)
		if runeValue == utf8.RuneError && size == 1 {
			fmt.Fprintf(&buffer, `\x%02x`, value[0])
			value = value[1:]
			continue
		}

		value = value[size:]

		switch runeValue {
		case '\n':
			buffer.WriteString(`\n`)
		case '\r':
			buffer.WriteString(`\r`)
		case '\t':
			buffer.WriteString(`\t`)
		case 0x1b:
			buffer.WriteString(`\x1b`)
		default:
			if unicode.IsControl(runeValue) {
				fmt.Fprintf(&buffer, `\u%04x`, runeValue)
			} else {
				buffer.WriteRune(runeValue)
			}
		}
	}
	return buffer.String()
}

func sensitiveKey(key string) bool {
	normalized := normalizeKey(key)
	if normalized == "" {
		return false
	}

	switch normalized {
	case "authorization", "proxyauthorization", "cookie", "setcookie",
		"password", "passwd", "pwd", "credential", "credentials", "secret",
		"musicu", "musica", "musicru", "musicra", "musicat",
		"phone", "phonenumber", "cellphone", "mobile",
		"email", "imei", "imsi", "deviceid", "deviceidentifier", "captcha",
		"verificationcode", "smscode":
		return true
	}
	return strings.Contains(normalized, "password") ||
		strings.Contains(normalized, "passwd") ||
		strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "token") ||
		strings.Contains(normalized, "csrf") ||
		strings.Contains(normalized, "signature") ||
		strings.Contains(normalized, "accesskey") ||
		strings.Contains(normalized, "apikey") ||
		strings.Contains(normalized, "sessionid") ||
		strings.Contains(normalized, "sessionkey") ||
		strings.Contains(normalized, "ssid") ||
		strings.Contains(normalized, "sskey") ||
		strings.HasSuffix(normalized, "cookie")
}

func normalizeKey(key string) string {
	lowerASCII := true

	for i := range len(key) {
		c := key[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			lowerASCII = false
			break
		}
	}

	if lowerASCII {
		return key
	}

	var builder strings.Builder
	builder.Grow(len(key))

	for _, r := range key {
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func valuesRequestEncrypted(values url.Values) bool {
	for key, entries := range values {
		for _, entry := range entries {
			if isResponseEncryptedHint(key, entry) {
				return true
			}
		}
	}
	return false
}

func isResponseEncryptedHint(key string, value any) bool {
	// EAPI uses e_r ("er" also accepted historically); dotted/dashed lookalikes must not match.
	return truthy(value) && utf8.ValidString(key) && (strings.EqualFold(key, "e_r") || strings.EqualFold(key, "er"))
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true
		}
	case json.Number:
		floatValue, err := typed.Float64()
		return err == nil && floatValue != 0
	}
	return false
}

type diagnosticWriter struct {
	out           io.Writer
	showSensitive bool
}

func (w *diagnosticWriter) Write(p []byte) (int, error) {
	output := redactDiagnostic(p, w.showSensitive)

	n, err := w.out.Write(output)
	if err != nil {
		return 0, err
	}

	if n != len(output) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}
