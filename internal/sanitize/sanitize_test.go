package sanitize

import (
	"net/url"
	"strings"
	"testing"
)

func TestBody(t *testing.T) {
	s := New([]string{"numero_pedido"})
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
	s := New(nil)
	u, _ := url.Parse("/api?pagina=2&access_token=abc&q=ana%40exemplo.com")
	if got, want := s.URL(u), "/api?pagina=2&access_token=[REMOVIDO]&q=[REMOVIDO]"; got != want {
		t.Errorf("URL = %s, esperado %s", got, want)
	}
	for _, secret := range []string{"Bearer abcdefgh12345", "eyJhbGciOi.eyJzdWIi.c2ln", "ghp_abcdefghijklmnopqrst", "123.456.789-09"} {
		if got := s.Text("erro: " + secret); got != "erro: [REMOVIDO]" {
			t.Errorf("Text não mascarou %s: %s", secret, got)
		}
	}
}
