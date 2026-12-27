package childenv

import (
	"slices"
	"strings"
	"testing"
)

func TestChildrenNeverSeeOurCredentials(t *testing.T) {
	for name := range stripped {
		t.Setenv(name, "segredo")
	}
	t.Setenv("INPUT_GITHUB-TOKEN", "segredo")
	t.Setenv("DA_APLICACAO", "ok")
	env := Build(map[string]string{"EXTRA": "1"})
	for _, kv := range env {
		if strings.HasSuffix(kv, "=segredo") {
			t.Errorf("vazou: %s", kv)
		}
	}
	if !slices.Contains(env, "DA_APLICACAO=ok") || !slices.Contains(env, "EXTRA=1") {
		t.Error("o ambiente da aplicação foi perdido")
	}
}

func TestExpand(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "segredo")
	t.Setenv("PORTA", "80")
	if got, err := Expand("${PORTA}:${X}", map[string]string{"X": "1"}); err != nil || got != "80:1" {
		t.Errorf("%q, %v", got, err)
	}
	for _, s := range []string{"${GITHUB_TOKEN}", "${NAO_EXISTE_AQUI}"} {
		if _, err := Expand(s, nil); err == nil {
			t.Errorf("%s foi aceita", s)
		}
	}
}
