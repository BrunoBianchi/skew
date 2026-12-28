// Package sanitize remove dados sensíveis antes de qualquer gravação.
package sanitize

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/url"
	"os"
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
	// ReleaseLab, provedores de IA, GitLab, Slack e AWS.
	regexp.MustCompile(`\b(?:rl_[A-Za-z0-9_-]{30,}|sk-[A-Za-z0-9_-]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})`),
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+`),
	regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b`),
}

// Uma senha dentro de um endereço, como em postgres://app:senha@banco/loja.
var userinfo = regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://)[^/\s:@]*:[^/\s@]+@`)

// Um valor com nome em texto livre: senha=abc, "token": "abc", Set-Cookie: sid=abc.
var assignment = regexp.MustCompile(`([A-Za-z][A-Za-z0-9_.-]*)(["']?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'[^']*'|[^\s,;&"')\]}]+)`)

// SessionError: ... é o nome de um erro, não de um segredo.
var errorName = regexp.MustCompile(`(?:Error|Exception|Warning)$`)

const minSecret = 8 // um valor menor que isso apareceria por acaso no meio de outras palavras

// Sanitizer mascara valores por nome de campo, por formato e, para os segredos conhecidos, por conteúdo.
type Sanitizer struct {
	keys    []string
	secrets *strings.Replacer
}

// New cria um Sanitizer com os campos padrão mais os informados. De env, uma lista de NOME=valor, os valores
// com nome sensível são mascarados onde quer que apareçam.
func New(extra, env []string) *Sanitizer {
	s := &Sanitizer{keys: append([]string{}, defaultKeys...)}
	for _, k := range extra {
		if k = normalize(k); k != "" {
			s.keys = append(s.keys, k)
		}
	}
	var pairs []string
	for _, kv := range env {
		if name, value, _ := strings.Cut(kv, "="); len(value) >= minSecret && s.sensitive(name) {
			pairs = append(pairs, value, mask)
		}
	}
	s.secrets = strings.NewReplacer(pairs...)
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
	t = s.secrets.Replace(t)
	t = userinfo.ReplaceAllString(t, "${1}"+mask+"@")
	for _, p := range patterns {
		t = p.ReplaceAllString(t, mask)
	}
	return assignment.ReplaceAllStringFunc(t, func(m string) string {
		x := assignment.FindStringSubmatch(m)
		if !s.sensitive(x[1]) || errorName.MatchString(x[1]) {
			return m
		}
		return x[1] + x[2] + mask
	})
}

// File reescreve um arquivo de texto com os dados sensíveis mascarados. Se não conseguir, apaga o arquivo:
// um registro a menos é melhor que um segredo guardado.
func (s *Sanitizer) File(path string) (err error) {
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp("", "releaselab-log-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	r, w := bufio.NewReader(in), bufio.NewWriter(out)
	for {
		line, readErr := r.ReadString('\n')
		if _, err := w.WriteString(s.Text(line)); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dst, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err = io.Copy(dst, out); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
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
