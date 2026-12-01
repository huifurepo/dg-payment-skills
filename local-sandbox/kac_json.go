package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxKACJSONDepth = 64

type kacInt int64

type kacDecimal struct {
	lexeme string
}

func (d kacDecimal) canonical() string {
	s := d.lexeme
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	dot := strings.IndexByte(s, '.')
	if dot < 0 {
		if neg {
			return "-" + s
		}
		return s
	}
	intPart := s[:dot]
	fracPart := s[dot+1:]
	scale := len(fracPart)
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		adjusted := -scale
		if scale == 0 {
			return "0"
		}
		if adjusted >= -6 {
			return "0." + strings.Repeat("0", scale)
		}
		return fmt.Sprintf("0E%d", adjusted)
	}
	adjusted := (len(digits) - 1) - scale
	prefix := ""
	if neg {
		prefix = "-"
	}
	if adjusted >= -6 {
		if len(digits) <= scale {
			return prefix + "0." + strings.Repeat("0", scale-len(digits)) + digits
		}
		split := len(digits) - scale
		return prefix + digits[:split] + "." + digits[split:]
	}
	coeff := digits
	if len(digits) > 1 {
		coeff = digits[:1] + "." + digits[1:]
	}
	return fmt.Sprintf("%s%sE%+d", prefix, coeff, adjusted)
}

type kacJSONParser struct {
	raw           string
	pos           int
	allowDecimals bool
}

func parseKACJSON(raw []byte, allowDecimals bool) (any, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("UTF-8 decoded JSON required")
	}
	p := &kacJSONParser{raw: string(raw), allowDecimals: allowDecimals}
	p.skipWS()
	val, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.raw) {
		return nil, errors.New("unexpected trailing JSON content")
	}
	return val, nil
}

func (p *kacJSONParser) skipWS() {
	for p.pos < len(p.raw) {
		switch p.raw[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *kacJSONParser) parseValue(depth int) (any, error) {
	if depth > maxKACJSONDepth {
		return nil, errors.New("JSON nesting limit exceeded")
	}
	p.skipWS()
	if p.pos >= len(p.raw) {
		return nil, errors.New("unexpected end of JSON")
	}
	switch p.raw[p.pos] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		return p.parseString()
	case 't':
		if strings.HasPrefix(p.raw[p.pos:], "true") {
			p.pos += 4
			return true, nil
		}
		return nil, errors.New("invalid JSON literal")
	case 'f':
		if strings.HasPrefix(p.raw[p.pos:], "false") {
			p.pos += 5
			return false, nil
		}
		return nil, errors.New("invalid JSON literal")
	case 'n':
		if strings.HasPrefix(p.raw[p.pos:], "null") {
			p.pos += 4
			return nil, nil
		}
		return nil, errors.New("invalid JSON literal")
	default:
		if p.raw[p.pos] == '-' || (p.raw[p.pos] >= '0' && p.raw[p.pos] <= '9') {
			return p.parseNumber()
		}
		return nil, fmt.Errorf("unexpected JSON token %q", p.raw[p.pos])
	}
}

func (p *kacJSONParser) parseObject(depth int) (map[string]any, error) {
	if depth > maxKACJSONDepth {
		return nil, errors.New("JSON nesting limit exceeded")
	}
	p.pos++ // '{'
	p.skipWS()
	out := map[string]any{}
	if p.pos < len(p.raw) && p.raw[p.pos] == '}' {
		p.pos++
		return out, nil
	}
	for {
		p.skipWS()
		if p.pos >= len(p.raw) || p.raw[p.pos] != '"' {
			return nil, errors.New("expected JSON object key")
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate JSON key %q", key)
		}
		p.skipWS()
		if p.pos >= len(p.raw) || p.raw[p.pos] != ':' {
			return nil, errors.New("expected ':' after JSON key")
		}
		p.pos++
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		out[key] = val
		p.skipWS()
		if p.pos >= len(p.raw) {
			return nil, errors.New("unterminated JSON object")
		}
		if p.raw[p.pos] == '}' {
			p.pos++
			return out, nil
		}
		if p.raw[p.pos] != ',' {
			return nil, errors.New("expected ',' or '}' in JSON object")
		}
		p.pos++
	}
}

func (p *kacJSONParser) parseArray(depth int) ([]any, error) {
	if depth > maxKACJSONDepth {
		return nil, errors.New("JSON nesting limit exceeded")
	}
	p.pos++ // '['
	p.skipWS()
	out := []any{}
	if p.pos < len(p.raw) && p.raw[p.pos] == ']' {
		p.pos++
		return out, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
		p.skipWS()
		if p.pos >= len(p.raw) {
			return nil, errors.New("unterminated JSON array")
		}
		if p.raw[p.pos] == ']' {
			p.pos++
			return out, nil
		}
		if p.raw[p.pos] != ',' {
			return nil, errors.New("expected ',' or ']' in JSON array")
		}
		p.pos++
	}
}

func (p *kacJSONParser) parseString() (string, error) {
	p.pos++ // '"'
	var b strings.Builder
	for p.pos < len(p.raw) {
		ch := p.raw[p.pos]
		if ch == '"' {
			p.pos++
			return b.String(), nil
		}
		if ch < 0x20 {
			return "", errors.New("unescaped control character in JSON string")
		}
		if ch == '\\' {
			p.pos++
			if p.pos >= len(p.raw) {
				return "", errors.New("unterminated escape in JSON string")
			}
			esc := p.raw[p.pos]
			p.pos++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				r1, err := p.readHex4()
				if err != nil {
					return "", err
				}
				if utf16.IsSurrogate(r1) {
					if r1 >= 0xD800 && r1 <= 0xDBFF && strings.HasPrefix(p.raw[p.pos:], `\u`) {
						p.pos += 2
						r2, err := p.readHex4()
						if err != nil {
							return "", err
						}
						if r2 < 0xDC00 || r2 > 0xDFFF {
							return "", errors.New("invalid UTF-16 surrogate pair in JSON string")
						}
						b.WriteRune(utf16.DecodeRune(r1, r2))
						continue
					}
					return "", errors.New("unpaired UTF-16 surrogate in JSON string")
				}
				b.WriteRune(r1)
			default:
				return "", fmt.Errorf("invalid JSON escape \\%c", esc)
			}
			continue
		}
		r, width := utf8.DecodeRuneInString(p.raw[p.pos:])
		if r == utf8.RuneError && width == 1 {
			return "", errors.New("invalid UTF-8 in JSON string")
		}
		b.WriteRune(r)
		p.pos += width
	}
	return "", errors.New("unterminated JSON string")
}

func (p *kacJSONParser) readHex4() (rune, error) {
	if p.pos+4 > len(p.raw) {
		return 0, errors.New("truncated \\uXXXX escape")
	}
	v, err := strconv.ParseUint(p.raw[p.pos:p.pos+4], 16, 16)
	if err != nil {
		return 0, errors.New("invalid \\uXXXX escape")
	}
	p.pos += 4
	return rune(v), nil
}

func (p *kacJSONParser) parseNumber() (any, error) {
	start := p.pos
	if p.raw[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.raw) {
			return nil, errors.New("invalid JSON number")
		}
	}
	if p.raw[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.raw) && p.raw[p.pos] >= '0' && p.raw[p.pos] <= '9' {
			return nil, errors.New("leading zero in JSON number")
		}
	} else if p.raw[p.pos] >= '1' && p.raw[p.pos] <= '9' {
		for p.pos < len(p.raw) && p.raw[p.pos] >= '0' && p.raw[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, errors.New("invalid JSON number")
	}
	isDecimal := false
	if p.pos < len(p.raw) && p.raw[p.pos] == '.' {
		isDecimal = true
		p.pos++
		if p.pos >= len(p.raw) || p.raw[p.pos] < '0' || p.raw[p.pos] > '9' {
			return nil, errors.New("invalid JSON decimal fraction")
		}
		for p.pos < len(p.raw) && p.raw[p.pos] >= '0' && p.raw[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.raw) && (p.raw[p.pos] == 'e' || p.raw[p.pos] == 'E') {
		return nil, errors.New("exponent JSON numbers are unsupported")
	}
	lexeme := p.raw[start:p.pos]
	if isDecimal {
		if !p.allowDecimals {
			return nil, errors.New("floating/decimal numbers unsupported in strict mode; use documented String")
		}
		if len(lexeme) > 128 {
			return nil, errors.New("decimal response token exceeds 128 bytes")
		}
		if strings.HasPrefix(lexeme, "-") && strings.Trim(lexeme[1:], "0.") == "" {
			return nil, errors.New("negative zero unsupported")
		}
		return kacDecimal{lexeme: lexeme}, nil
	}
	if lexeme == "-0" {
		return nil, errors.New("negative zero integer unsupported")
	}
	n, err := strconv.ParseInt(lexeme, 10, 64)
	if err != nil {
		return nil, errors.New("integer outside signed 64-bit range")
	}
	return kacInt(n), nil
}

func canonicalKACJSON(value any) (string, error) {
	var b strings.Builder
	if err := writeCanonicalKACValue(&b, value, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeCanonicalKACValue(b *strings.Builder, value any, depth int) error {
	if depth > maxKACJSONDepth {
		return errors.New("JSON nesting limit exceeded")
	}
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
		return nil
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
		return nil
	case string:
		return writeCanonicalKACString(b, v)
	case kacInt:
		b.WriteString(strconv.FormatInt(int64(v), 10))
		return nil
	case int:
		b.WriteString(strconv.Itoa(v))
		return nil
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
		return nil
	case kacDecimal:
		b.WriteString(v.canonical())
		return nil
	case []any:
		b.WriteByte('[')
		for i, elem := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalKACValue(b, elem, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	case []map[string]any:
		b.WriteByte('[')
		for i, elem := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalKACValue(b, elem, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	case []string:
		b.WriteByte('[')
		for i, elem := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalKACString(b, elem); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k, item := range v {
			if item == nil {
				continue
			}
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16(keys[i], keys[j]) < 0
		})
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalKACString(b, k); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := writeCanonicalKACValue(b, v[k], depth+1); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	default:
		return fmt.Errorf("unsupported KAC JSON type %T", value)
	}
}

func compareUTF16(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] < ub[i] {
			return -1
		}
		if ua[i] > ub[i] {
			return 1
		}
	}
	if len(ua) < len(ub) {
		return -1
	}
	if len(ua) > len(ub) {
		return 1
	}
	return 0
}

func writeCanonicalKACString(b *strings.Builder, s string) error {
	if !utf8.ValidString(s) {
		return errors.New("invalid UTF-8 string")
	}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || (r >= 0x7F && r <= 0x9F) || r == '\u2028' || r == '\u2029' {
				fmt.Fprintf(b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return nil
}

func signKACData(data map[string]any, key *rsa.PrivateKey) (string, error) {
	canonical, err := canonicalKACJSON(data)
	if err != nil {
		return "", err
	}
	return signRaw(canonical, key)
}

func verifyKACData(data map[string]any, signature string, key *rsa.PublicKey) error {
	canonical, err := canonicalKACJSON(data)
	if err != nil {
		return err
	}
	return verifyRaw(canonical, signature, key)
}

func kacDataDigest(data map[string]any) (string, error) {
	canonical, err := canonicalKACJSON(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(canonical))
	return "sha256:" + base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func kacLogicalDataDigest(data map[string]any, decrypted map[string]string) (string, error) {
	if len(decrypted) == 0 {
		return kacDataDigest(data)
	}
	logical := make(map[string]any, len(data))
	for k, v := range data {
		logical[k] = v
	}
	for k, plain := range decrypted {
		logical[k] = map[string]any{"_decrypted_plaintext": plain}
	}
	return kacDataDigest(logical)
}

func decryptRSAPKCS1v15(ciphertextB64 string, key *rsa.PrivateKey) (string, error) {
	if key == nil {
		return "", errors.New("gateway private key unavailable")
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return "", errors.New("invalid base64 RSA ciphertext")
	}
	if len(raw) != key.Size() {
		return "", errors.New("invalid RSA ciphertext length")
	}
	plain, err := rsa.DecryptPKCS1v15(rand.Reader, key, raw)
	if err != nil {
		return "", errors.New("RSA PKCS1v15 decryption failed")
	}
	if len(plain) == 0 || len(plain) > 64 || !utf8.Valid(plain) {
		return "", errors.New("decrypted sensitive plaintext violates length/UTF-8 contract")
	}
	return string(plain), nil
}

func kacToPlainJSON(value any) any {
	switch v := value.(type) {
	case kacInt:
		return int64(v)
	case kacDecimal:
		return v.lexeme
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = kacToPlainJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = kacToPlainJSON(item)
		}
		return out
	default:
		return value
	}
}
