package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const canonicalTimeLayout = "2006-01-02T15:04:05.000Z"

// ValidateIdempotencyKey enforces §27.7: 1..150 printable non-space ASCII bytes (0x21..0x7E).
func ValidateIdempotencyKey(key string) error {
	if len(key) < 1 || len(key) > 150 {
		return &ValidationError{
			Sentinel: ErrInvalidIdempotencyKey,
			Message:  "Idempotency-Key must be 1 to 150 printable ASCII characters without spaces",
			Details:  []ValidationDetail{{Field: "Idempotency-Key", Reason: "length must be 1..150"}},
		}
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7E {
			return &ValidationError{
				Sentinel: ErrInvalidIdempotencyKey,
				Message:  "Idempotency-Key must contain only printable ASCII characters without spaces",
				Details:  []ValidationDetail{{Field: "Idempotency-Key", Reason: "must be printable ASCII 0x21..0x7E"}},
			}
		}
	}
	return nil
}

// CanonicalCreateJob holds the validated, normalized create-job fields and SHA-256 request hash (§27.7).
type CanonicalCreateJob struct {
	Type           string
	Queue          string
	PayloadVersion uint16
	PayloadRaw     string // Validated UTF-8 JSON text preserving numeric tokens
	MaxAttempts    int
	ScheduledAt    *time.Time // UTC truncated to millisecond precision, or nil for immediate
	CanonicalJSON  []byte
	RequestHash    string
}

// CanonicalizeCreateJobRequest validates raw JSON strictly (rejecting duplicate object keys at any depth,
// preserving numeric tokens, normalizing defaults and UTC ms timestamps) and produces the §27.7 SHA-256 hash.
func CanonicalizeCreateJobRequest(rawBody []byte, reg *Registry, defaultPayloadVersion uint16, defaultMaxAttempts int) (CanonicalCreateJob, error) {
	if !utf8.Valid(rawBody) {
		return CanonicalCreateJob{}, ErrInvalidJSON
	}

	root, err := parseStrictJSON(rawBody)
	if err != nil {
		return CanonicalCreateJob{}, err
	}
	if root.kind != jsonKindObject {
		return CanonicalCreateJob{}, &ValidationError{
			Sentinel: ErrInvalidJSON,
			Message:  "request body must be a JSON object",
		}
	}

	var (
		jobType        string
		hasType        bool
		providedQueue  string
		payloadVal     *jsonValue
		payloadVersion = defaultPayloadVersion
		maxAttempts    = defaultMaxAttempts
		scheduledAt    *time.Time
	)

	for _, entry := range root.obj {
		switch entry.key {
		case "type":
			if entry.val.kind != jsonKindString {
				return CanonicalCreateJob{}, invalidFieldErr("type", "must be a string")
			}
			jobType = entry.val.str
			hasType = true
		case "queue":
			if entry.val.kind == jsonKindNull {
				continue
			}
			if entry.val.kind != jsonKindString {
				return CanonicalCreateJob{}, invalidFieldErr("queue", "must be a string")
			}
			providedQueue = entry.val.str
		case "payload":
			payloadVal = entry.val
		case "payload_version":
			if entry.val.kind == jsonKindNull {
				continue
			}
			v, err := parseUint16Token(entry.val)
			if err != nil || v == 0 {
				return CanonicalCreateJob{}, invalidFieldErr("payload_version", "must be a positive integer")
			}
			payloadVersion = v
		case "max_attempts":
			if entry.val.kind == jsonKindNull {
				continue
			}
			v, err := parseIntToken(entry.val)
			if err != nil {
				return CanonicalCreateJob{}, invalidFieldErr("max_attempts", "must be an integer")
			}
			maxAttempts = v
		case "scheduled_at":
			if entry.val.kind == jsonKindNull {
				scheduledAt = nil
				continue
			}
			if entry.val.kind != jsonKindString {
				return CanonicalCreateJob{}, invalidFieldErr("scheduled_at", "must be an RFC3339 timestamp string")
			}
			parsed, err := time.Parse(time.RFC3339Nano, entry.val.str)
			if err != nil {
				return CanonicalCreateJob{}, &ValidationError{
					Sentinel: ErrValidationFailed,
					Message:  "scheduled_at must be a valid RFC3339 timestamp",
					Details:  []ValidationDetail{{Field: "scheduled_at", Reason: "must be valid RFC3339"}},
				}
			}
			norm := parsed.UTC().Truncate(time.Millisecond)
			scheduledAt = &norm
		default:
			return CanonicalCreateJob{}, &ValidationError{
				Sentinel: ErrInvalidJSON,
				Message:  fmt.Sprintf("unknown field %q", entry.key),
				Details:  []ValidationDetail{{Field: entry.key, Reason: "unknown field"}},
			}
		}
	}

	if !hasType || jobType == "" {
		return CanonicalCreateJob{}, &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "type is required",
			Details:  []ValidationDetail{{Field: "type", Reason: "is required"}},
		}
	}
	if payloadVal == nil || payloadVal.kind != jsonKindObject {
		return CanonicalCreateJob{}, &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  "payload must be a JSON object",
			Details:  []ValidationDetail{{Field: "payload", Reason: "must be a JSON object"}},
		}
	}
	if maxAttempts < MinMaxAttempts || maxAttempts > MaxMaxAttempts {
		return CanonicalCreateJob{}, &ValidationError{
			Sentinel: ErrValidationFailed,
			Message:  fmt.Sprintf("max_attempts must be between %d and %d", MinMaxAttempts, MaxMaxAttempts),
			Details:  []ValidationDetail{{Field: "max_attempts", Reason: fmt.Sprintf("must be %d..%d", MinMaxAttempts, MaxMaxAttempts)}},
		}
	}

	spec, err := reg.Lookup(jobType, payloadVersion)
	if err != nil {
		return CanonicalCreateJob{}, err
	}
	queue, err := reg.ResolveQueue(jobType, providedQueue)
	if err != nil {
		return CanonicalCreateJob{}, err
	}

	payloadRaw := rawBody[payloadVal.start:payloadVal.end]
	if spec.ValidatePayload != nil {
		if err := spec.ValidatePayload(payloadRaw); err != nil {
			return CanonicalCreateJob{}, err
		}
	}

	var schedVal *jsonValue
	if scheduledAt == nil {
		schedVal = &jsonValue{kind: jsonKindNull}
	} else {
		schedVal = &jsonValue{kind: jsonKindString, str: scheduledAt.Format(canonicalTimeLayout)}
	}

	canonicalObj := &jsonValue{
		kind: jsonKindObject,
		obj: []jsonEntry{
			{key: "max_attempts", val: &jsonValue{kind: jsonKindNumber, raw: strconv.Itoa(maxAttempts)}},
			{key: "payload", val: payloadVal},
			{key: "payload_version", val: &jsonValue{kind: jsonKindNumber, raw: strconv.FormatUint(uint64(payloadVersion), 10)}},
			{key: "queue", val: &jsonValue{kind: jsonKindString, str: queue}},
			{key: "scheduled_at", val: schedVal},
			{key: "type", val: &jsonValue{kind: jsonKindString, str: jobType}},
		},
	}

	var buf bytes.Buffer
	writeCanonicalJSON(&buf, canonicalObj)
	canonicalBytes := buf.Bytes()
	sum := sha256.Sum256(canonicalBytes)

	return CanonicalCreateJob{
		Type:           jobType,
		Queue:          queue,
		PayloadVersion: payloadVersion,
		PayloadRaw:     string(payloadRaw),
		MaxAttempts:    maxAttempts,
		ScheduledAt:    scheduledAt,
		CanonicalJSON:  canonicalBytes,
		RequestHash:    hex.EncodeToString(sum[:]),
	}, nil
}

func invalidFieldErr(field, reason string) error {
	return &ValidationError{
		Sentinel: ErrInvalidJSON,
		Message:  field + " " + reason,
		Details:  []ValidationDetail{{Field: field, Reason: reason}},
	}
}

func parseIntToken(v *jsonValue) (int, error) {
	if v.kind != jsonKindNumber {
		return 0, ErrInvalidJSON
	}
	return strconv.Atoi(v.raw)
}

func parseUint16Token(v *jsonValue) (uint16, error) {
	if v.kind != jsonKindNumber {
		return 0, ErrInvalidJSON
	}
	u, err := strconv.ParseUint(v.raw, 10, 16)
	if err != nil {
		return 0, err
	}
	return uint16(u), nil
}

type jsonKind uint8

const (
	jsonKindNull jsonKind = iota
	jsonKindBool
	jsonKindNumber
	jsonKindString
	jsonKindArray
	jsonKindObject
)

type jsonEntry struct {
	key string
	val *jsonValue
}

type jsonValue struct {
	kind  jsonKind
	boolV bool
	raw   string // exact numeric token
	str   string // decoded UTF-8 string
	arr   []*jsonValue
	obj   []jsonEntry
	start int
	end   int
}

type jsonParser struct {
	data []byte
	pos  int
}

func parseStrictJSON(data []byte) (*jsonValue, error) {
	p := &jsonParser{data: data}
	p.skipWS()
	val, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.data) {
		return nil, ErrInvalidJSON
	}
	return val, nil
}

func (p *jsonParser) skipWS() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsonParser) parseValue() (*jsonValue, error) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, ErrInvalidJSON
	}
	start := p.pos
	switch p.data[p.pos] {
	case '{':
		return p.parseObject(start)
	case '[':
		return p.parseArray(start)
	case '"':
		s, err := p.parseString()
		if err != nil {
			return nil, err
		}
		return &jsonValue{kind: jsonKindString, str: s, start: start, end: p.pos}, nil
	case 't':
		if bytes.HasPrefix(p.data[p.pos:], []byte("true")) {
			p.pos += 4
			return &jsonValue{kind: jsonKindBool, boolV: true, start: start, end: p.pos}, nil
		}
		return nil, ErrInvalidJSON
	case 'f':
		if bytes.HasPrefix(p.data[p.pos:], []byte("false")) {
			p.pos += 5
			return &jsonValue{kind: jsonKindBool, boolV: false, start: start, end: p.pos}, nil
		}
		return nil, ErrInvalidJSON
	case 'n':
		if bytes.HasPrefix(p.data[p.pos:], []byte("null")) {
			p.pos += 4
			return &jsonValue{kind: jsonKindNull, start: start, end: p.pos}, nil
		}
		return nil, ErrInvalidJSON
	default:
		if p.data[p.pos] == '-' || (p.data[p.pos] >= '0' && p.data[p.pos] <= '9') {
			return p.parseNumber(start)
		}
		return nil, ErrInvalidJSON
	}
}

func (p *jsonParser) parseObject(start int) (*jsonValue, error) {
	p.pos++ // skip '{'
	p.skipWS()
	var entries []jsonEntry
	seen := make(map[string]struct{})
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		return &jsonValue{kind: jsonKindObject, obj: entries, start: start, end: p.pos}, nil
	}
	for {
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return nil, ErrInvalidJSON
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, exists := seen[key]; exists {
			return nil, &ValidationError{
				Sentinel: ErrDuplicateJSONKey,
				Message:  "duplicate JSON object key",
				Details:  []ValidationDetail{{Field: key, Reason: "duplicate object key"}},
			}
		}
		seen[key] = struct{}{}

		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, ErrInvalidJSON
		}
		p.pos++

		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		entries = append(entries, jsonEntry{key: key, val: val})

		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, ErrInvalidJSON
		}
		if p.data[p.pos] == '}' {
			p.pos++
			return &jsonValue{kind: jsonKindObject, obj: entries, start: start, end: p.pos}, nil
		}
		if p.data[p.pos] != ',' {
			return nil, ErrInvalidJSON
		}
		p.pos++
	}
}

func (p *jsonParser) parseArray(start int) (*jsonValue, error) {
	p.pos++ // skip '['
	p.skipWS()
	var items []*jsonValue
	if p.pos < len(p.data) && p.data[p.pos] == ']' {
		p.pos++
		return &jsonValue{kind: jsonKindArray, arr: items, start: start, end: p.pos}, nil
	}
	for {
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		items = append(items, val)
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, ErrInvalidJSON
		}
		if p.data[p.pos] == ']' {
			p.pos++
			return &jsonValue{kind: jsonKindArray, arr: items, start: start, end: p.pos}, nil
		}
		if p.data[p.pos] != ',' {
			return nil, ErrInvalidJSON
		}
		p.pos++
	}
}

func (p *jsonParser) parseNumber(start int) (*jsonValue, error) {
	if p.data[p.pos] == '-' {
		p.pos++
	}
	if p.pos >= len(p.data) {
		return nil, ErrInvalidJSON
	}
	if p.data[p.pos] == '0' {
		p.pos++
	} else if p.data[p.pos] >= '1' && p.data[p.pos] <= '9' {
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, ErrInvalidJSON
	}

	if p.pos < len(p.data) && p.data[p.pos] == '.' {
		p.pos++
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return nil, ErrInvalidJSON
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}

	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return nil, ErrInvalidJSON
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}

	return &jsonValue{
		kind:  jsonKindNumber,
		raw:   string(p.data[start:p.pos]),
		start: start,
		end:   p.pos,
	}, nil
}

func (p *jsonParser) parseString() (string, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != '"' {
		return "", ErrInvalidJSON
	}
	p.pos++
	var out bytes.Buffer
	for p.pos < len(p.data) {
		b := p.data[p.pos]
		if b == '"' {
			p.pos++
			return out.String(), nil
		}
		if b < 0x20 {
			return "", ErrInvalidJSON
		}
		if b == '\\' {
			p.pos++
			if p.pos >= len(p.data) {
				return "", ErrInvalidJSON
			}
			switch p.data[p.pos] {
			case '"', '\\', '/':
				out.WriteByte(p.data[p.pos])
				p.pos++
			case 'b':
				out.WriteByte('\b')
				p.pos++
			case 'f':
				out.WriteByte('\f')
				p.pos++
			case 'n':
				out.WriteByte('\n')
				p.pos++
			case 'r':
				out.WriteByte('\r')
				p.pos++
			case 't':
				out.WriteByte('\t')
				p.pos++
			case 'u':
				r, err := p.parseUnicodeEscape()
				if err != nil {
					return "", err
				}
				out.WriteRune(r)
			default:
				return "", ErrInvalidJSON
			}
			continue
		}
		r, size := utf8.DecodeRune(p.data[p.pos:])
		if r == utf8.RuneError && size == 1 {
			return "", ErrInvalidJSON
		}
		out.Write(p.data[p.pos : p.pos+size])
		p.pos += size
	}
	return "", ErrInvalidJSON
}

func (p *jsonParser) parseUnicodeEscape() (rune, error) {
	// p.data[p.pos] == 'u'
	r1, err := p.readHex4()
	if err != nil {
		return 0, err
	}
	if utf16.IsSurrogate(r1) {
		if p.pos+2 > len(p.data) || p.data[p.pos] != '\\' || p.data[p.pos+1] != 'u' {
			return 0, ErrInvalidJSON
		}
		p.pos++ // point to 'u'
		r2, err := p.readHex4()
		if err != nil {
			return 0, err
		}
		decoded := utf16.DecodeRune(r1, r2)
		if decoded == utf8.RuneError {
			return 0, ErrInvalidJSON
		}
		return decoded, nil
	}
	return r1, nil
}

func (p *jsonParser) readHex4() (rune, error) {
	if p.pos+5 > len(p.data) {
		return 0, ErrInvalidJSON
	}
	v, err := strconv.ParseUint(string(p.data[p.pos+1:p.pos+5]), 16, 16)
	if err != nil {
		return 0, ErrInvalidJSON
	}
	p.pos += 5
	return rune(v), nil
}

// writeCanonicalJSON implements §27.7 compact UTF-8 JSON with sorted keys and exact numeric tokens.
func writeCanonicalJSON(buf *bytes.Buffer, v *jsonValue) {
	switch v.kind {
	case jsonKindNull:
		buf.WriteString("null")
	case jsonKindBool:
		if v.boolV {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case jsonKindNumber:
		buf.WriteString(v.raw)
	case jsonKindString:
		writeCanonicalString(buf, v.str)
	case jsonKindArray:
		buf.WriteByte('[')
		for i, item := range v.arr {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalJSON(buf, item)
		}
		buf.WriteByte(']')
	case jsonKindObject:
		sorted := make([]jsonEntry, len(v.obj))
		copy(sorted, v.obj)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].key < sorted[j].key
		})
		buf.WriteByte('{')
		for i, entry := range sorted {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalString(buf, entry.key)
			buf.WriteByte(':')
			writeCanonicalJSON(buf, entry.val)
		}
		buf.WriteByte('}')
	}
}

func writeCanonicalString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r >= 0x00 && r <= 0x1F:
			fmt.Fprintf(buf, `\u%04x`, r)
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
}
