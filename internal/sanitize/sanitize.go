// Package sanitize remove dados sensíveis antes de qualquer gravação.
package sanitize

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/url"
	"regexp"
	"strings"
)

const mask = "[REMOVIDO]"

var defaultKeys = []string{
	"password", "passwd", "senha", "secret", "token", "authorization", "cookie", "session",
	"apikey", "accesskey", "privatekey", "credential", "cpf", "cnpj", "cartao", "cardnumber",
	"cvv", "email",
}

var patterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]*)?`),
	regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{16,}`),
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+`),
	regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b`),
}

// Sanitizer mascara valores por nome de campo e por formato.
type Sanitizer struct{ keys []string }

// New cria um Sanitizer com os campos padrão mais os informados.
func New(extra []string) *Sanitizer {
	s := &Sanitizer{keys: append([]string{}, defaultKeys...)}
	for _, k := range extra {
		if k = normalize(k); k != "" {
			s.keys = append(s.keys, k)
		}
	}
	return s
}

func normalize(k string) string {
	return strings.NewReplacer("_", "", "-", "", ".", "", " ", "").Replace(strings.ToLower(k))
}

func (s *Sanitizer) sensitive(key string) bool {
	key = normalize(key)
	for _, k := range s.keys {
		if strings.Contains(key, k) {
			return true
		}
	}
	return false
}

// Text mascara credenciais e dados pessoais reconhecíveis em texto livre.
func (s *Sanitizer) Text(t string) string {
	for _, p := range patterns {
		t = p.ReplaceAllString(t, mask)
	}
	return t
}

// URL devolve caminho e query, com parâmetros sensíveis mascarados.
func (s *Sanitizer) URL(u *url.URL) string {
	path := s.Text(u.EscapedPath())
	if u.RawQuery == "" {
		return path
	}
	return path + "?" + s.query(u.RawQuery)
}

func (s *Sanitizer) query(raw string) string {
	parts := strings.Split(raw, "&")
	for i, p := range parts {
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		key, err := url.QueryUnescape(k)
		if err != nil {
			key = k
		}
		if val, err := url.QueryUnescape(v); err != nil || s.sensitive(key) || s.Text(val) != val {
			parts[i] = k + "=" + mask
		}
	}
	return strings.Join(parts, "&")
}

// Body mascara um corpo HTTP. Formatos que não dá para mascarar com segurança são omitidos.
func (s *Sanitizer) Body(contentType string, body []byte) string {
	if len(bytes.TrimSpace(body)) == 0 {
		return ""
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	switch {
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return "[omitido: JSON inválido]"
		}
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(s.walk(v)); err != nil {
			return "[omitido]"
		}
		return strings.TrimSpace(out.String())
	case mt == "application/x-www-form-urlencoded":
		return s.query(string(body))
	default:
		return "[omitido: " + mt + "]"
	}
}

func (s *Sanitizer) walk(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if s.sensitive(k) {
				t[k] = mask
			} else {
				t[k] = s.walk(val)
			}
		}
	case []any:
		for i := range t {
			t[i] = s.walk(t[i])
		}
	case string:
		return s.Text(t)
	}
	return v
}
