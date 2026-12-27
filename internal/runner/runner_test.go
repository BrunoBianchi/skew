package runner

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/control"
	"github.com/BrunoBianchi/skew/internal/playwright"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

func TestClassify(t *testing.T) {
	pass, fail := playwright.Result{Ran: 1}, playwright.Result{Ran: 1, Failed: 1}
	for name, c := range map[string]struct {
		res        playwright.Result
		st         control.State
		transition bool
		want       verdict.Status
	}{
		"passou depois da troca":        {pass, control.State{Begins: 1, Switched: true}, true, verdict.Pass},
		"falhou depois da troca":        {fail, control.State{Begins: 1, Switched: true}, true, verdict.Fail},
		"nunca trocou":                  {pass, control.State{Begins: 1}, true, verdict.Inconclusive},
		"controle também exige troca":   {pass, control.State{Begins: 1}, false, verdict.Inconclusive},
		"falhou antes da troca":         {fail, control.State{Begins: 1}, true, verdict.Inconclusive},
		"controle falha antes da troca": {fail, control.State{Begins: 1}, false, verdict.Fail},
		"não usa a fixture":             {pass, control.State{}, true, verdict.Inconclusive},
		"nenhum teste":                  {playwright.Result{}, control.State{}, true, verdict.Inconclusive},
		"dois testes no cenário":        {playwright.Result{Ran: 2}, control.State{Begins: 2, Switched: true}, true, verdict.Inconclusive},
		"B não subiu":                   {fail, control.State{Begins: 1, SwitchError: "x"}, true, verdict.Inconclusive},
		"B não subiu e teste engoliu":   {pass, control.State{Begins: 1, SwitchError: "x"}, true, verdict.Inconclusive},
	} {
		got, msg := classify(observed{res: &c.res, state: c.st, transition: c.transition, requests: 1}, "")
		if got != c.want {
			t.Errorf("%s: %s (%s), esperado %s", name, got, msg, c.want)
		}
		if got == verdict.Inconclusive && msg == "" {
			t.Errorf("%s: inconclusivo sem explicação", name)
		}
	}
}

// Um teste verde contra outro endereço não testou nada.
func TestClassifyRequiresTrafficThroughTheProxy(t *testing.T) {
	got, msg := classify(observed{res: &playwright.Result{Ran: 1}, state: control.State{Begins: 1, Switched: true}, transition: true}, "")
	if got != verdict.Inconclusive || !strings.Contains(msg, "caminhos relativos") {
		t.Errorf("%s: %s", got, msg)
	}
}

func TestMessagesFollowTheTestLanguage(t *testing.T) {
	for python, want := range map[bool]string{false: "release.switchTo('B')", true: `release.switch_to("B")`} {
		_, msg := classify(observed{res: &playwright.Result{Ran: 1}, state: control.State{Begins: 1}, requests: 1, python: python}, "")
		if !strings.Contains(msg, want) {
			t.Errorf("python=%v: %s", python, msg)
		}
	}
}

func TestProbeValue(t *testing.T) {
	if v, err := probeValue("p", []byte(`{"a":{"total":1}}`), "a.total"); err != nil || v != 1.0 {
		t.Errorf("%v, %v", v, err)
	}
	if v, _ := probeValue("p", []byte("ok\n"), ""); v != "ok" {
		t.Errorf("texto: %v", v)
	}
	if _, err := probeValue("p", []byte(`{}`), "total"); err == nil {
		t.Error("campo ausente deveria falhar")
	}
}

// O que a aplicação escreve só vai para o relatório depois de mascarado.
func TestLogsAreMasked(t *testing.T) {
	t.Setenv("PAGAMENTOS_TOKEN", "valor-do-ambiente")
	cfg := &config.Config{Versions: map[string]config.Version{"A": {Env: map[string]string{"SECRET_KEY": "valor-da-config"}}}}
	logs := &logFiles{dir: t.TempDir()}
	io.WriteString(logs.open("server-A.log"), "pago com valor-do-ambiente\nassinado com valor-da-config\nERROR quantity é obrigatório\n")
	logs.close(Sanitizer(cfg))
	got, err := os.ReadFile(filepath.Join(logs.dir, "server-A.log"))
	if want := "pago com [REMOVIDO]\nassinado com [REMOVIDO]\nERROR quantity é obrigatório\n"; err != nil || string(got) != want {
		t.Errorf("registro: %q %v", got, err)
	}
}
