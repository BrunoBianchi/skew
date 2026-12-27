package sanitize

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBody(t *testing.T) {
	s := New([]string{"numero_pedido"}, nil)
	for _, c := range []struct{ ct, in, want string }{
		{"application/json", `{"quantidade":10}`, `{"quantidade":10}`},
		{"application/json; charset=utf-8", `{"user":{"Senha":"x","access_token":"y"},"ok":true}`,
			`{"ok":true,"user":{"Senha":"[REMOVIDO]","access_token":"[REMOVIDO]"}}`},
		{"application/json", `[{"obs":"fale com ana@exemplo.com"}]`, `[{"obs":"fale com [REMOVIDO]"}]`},
		{"application/json", `{"numeroPedido":7,"n":12345678901234567890}`, `{"n":12345678901234567890,"numeroPedido":"[REMOVIDO]"}`},
		{"application/problem+json", `{"a":1}`, `{"a":1}`},
		{"application/x-www-form-urlencoded", "qtd=1&senha=abc&obs=ana%40exemplo.com", "qtd=1&senha=[REMOVIDO]&obs=[REMOVIDO]"},
	} {
		if got := s.Body(c.ct, []byte(c.in)); got != c.want {
			t.Errorf("Body(%s, %s)\n obtido   %s\n esperado %s", c.ct, c.in, got, c.want)
		}
	}
	// O que não dá para interpretar não pode vazar.
	for ct, in := range map[string]string{"application/json": `{"senha":"abc`, "text/plain": "senha=abc", "": "abc"} {
		if got := s.Body(ct, []byte(in)); strings.Contains(got, "abc") {
			t.Errorf("Body(%q) vazou o conteúdo: %s", ct, got)
		}
	}
}

func TestURLAndText(t *testing.T) {
	s := New(nil, nil)
	u, _ := url.Parse("/api?pagina=2&access_token=abc&q=ana%40exemplo.com")
	if got, want := s.URL(u), "/api?pagina=2&access_token=[REMOVIDO]&q=[REMOVIDO]"; got != want {
		t.Errorf("URL = %s, esperado %s", got, want)
	}
	x := strings.Repeat("x", 40)
	for _, secret := range []string{"Bearer abcdefgh12345", "eyJhbGciOi.eyJzdWIi.c2ln", "ghp_abcdefghijklmnopqrst", "123.456.789-09",
		"rl_" + x, "sk-proj-" + x, "glpat-" + x, "xoxb-" + x, "AKIA" + strings.Repeat("A", 16)} {
		if got := s.Text("erro: " + secret); got != "erro: [REMOVIDO]" {
			t.Errorf("Text não mascarou %s: %s", secret, got)
		}
	}
}

func TestLog(t *testing.T) {
	s := New(nil, []string{"SECRET_KEY=chave-do-teste", "STRIPE_TOKEN=curto", "HOME=/home/pessoa"})
	for in, want := range map[string]string{
		"conectando em postgres://app:s3nh4@localhost:5432/loja": "conectando em postgres://[REMOVIDO]@localhost:5432/loja",
		`POST /login {"usuario":"ana","senha":"a \"b\" c"}`:      `POST /login {"usuario":"ana","senha":[REMOVIDO]}`,
		"Set-Cookie: sid=abc123; Path=/":                         "Set-Cookie: [REMOVIDO]; Path=/",
		"DB_PASSWORD=abc user=ana":                               "DB_PASSWORD=[REMOVIDO] user=ana",
		"assinado com chave-do-teste":                            "assinado com [REMOVIDO]",
		// O que ajuda a entender a falha continua legível.
		"TypeError: Cannot read properties of undefined (reading 'quantity')":  "TypeError: Cannot read properties of undefined (reading 'quantity')",
		"SyntaxError: Unexpected token '<', \"<!doctype \"":                    "SyntaxError: Unexpected token '<', \"<!doctype \"",
		"SessionError: a sessão expirou":                                       "SessionError: a sessão expirou",
		"classe risk-assessment-panel-header-row":                              "classe risk-assessment-panel-header-row",
		"GET http://localhost:3000/api/orders → HTTP 400 em /home/pessoa/loja": "GET http://localhost:3000/api/orders → HTTP 400 em /home/pessoa/loja",
	} {
		if got := s.Text(in); got != want {
			t.Errorf("Text(%q)\n obtido   %s\n esperado %s", in, got, want)
		}
	}
}

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	long := strings.Repeat("x", 100_000)
	os.WriteFile(path, []byte("ok\ntoken=abc\n"+long+"\nsem fim de linha: ana@exemplo.com"), 0o644)
	if err := New(nil, nil).File(path); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if want := "ok\ntoken=[REMOVIDO]\n" + long + "\nsem fim de linha: [REMOVIDO]"; string(got) != want {
		t.Errorf("arquivo: %.80q", got)
	}
}
