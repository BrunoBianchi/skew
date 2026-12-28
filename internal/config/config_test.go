package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, yaml string, o Overrides) (*Config, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "releaselab.yml")
	if err := os.WriteFile(f, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(f, o)
}

const minimal = `
project: x
app: {start: ./app, env: {MODO: teste, X: "1"}}
versions:
  A: {git: auto, env: {X: "2"}}
scenarios: [{id: s, test: a.spec.ts}]
`

func TestDefaults(t *testing.T) {
	c, err := load(t, minimal, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	a, b := c.Versions["A"], c.Versions["B"]
	if a.Git != "auto" || a.Start != "./app" || a.Env["X"] != "2" || a.Env["MODO"] != "teste" {
		t.Errorf("A não herdou app: %+v", a)
	}
	if b.Git != "" || b.Start != "./app" || b.Env["X"] != "1" {
		t.Errorf("B deveria ser a pasta atual: %+v", b)
	}
	if s := c.Scenarios[0]; len(s.Transitions) != 3 || s.Repeat != 1 {
		t.Errorf("padrões do cenário: %+v", s)
	}
}

func TestOverrides(t *testing.T) {
	c, err := load(t, minimal, Overrides{RefA: "v1.0", RefB: "main", Transition: "A-B", Repeat: 3})
	if err != nil {
		t.Fatal(err)
	}
	if c.Versions["A"].Git != "v1.0" || c.Versions["B"].Git != "main" || c.Scenarios[0].Repeat != 3 || len(c.Scenarios[0].Transitions) != 1 {
		t.Errorf("overrides ignorados: %+v", c)
	}
	if _, err := load(t, minimal, Overrides{Scenario: "nada"}); err == nil {
		t.Error("cenário inexistente foi aceito")
	}
}

func TestProfiles(t *testing.T) {
	custom := strings.Replace(minimal, "project: x", "project: x\nprofiles: {quick: {max_duration: 1m}, noite: {repeat: 5}}", 1)
	for _, c := range []struct {
		yaml, profile string
		transitions   int
		repeat        int
		limit         time.Duration
	}{
		{minimal, "", 3, 1, 0},
		{minimal, "quick", 1, 1, 3 * time.Minute},
		{minimal, "release", 3, 1, 15 * time.Minute},
		{custom, "quick", 1, 1, time.Minute},
		{custom, "noite", 3, 5, 0},
	} {
		got, err := load(t, c.yaml, Overrides{Profile: c.profile})
		if err != nil {
			t.Fatal(err)
		}
		s := got.Scenarios[0]
		if len(s.Transitions) != c.transitions || s.Repeat != c.repeat || got.MaxDuration != c.limit || got.Profile != c.profile {
			t.Errorf("%s: %+v, limite %s", c.profile, s, got.MaxDuration)
		}
	}
	if got, _ := load(t, minimal, Overrides{Profile: "quick", Transition: "B-B", Repeat: 2}); got.Scenarios[0].Transitions[0] != "B-B" || got.Scenarios[0].Repeat != 2 {
		t.Error("a linha de comando vence o perfil")
	}
	if _, err := load(t, minimal, Overrides{Profile: "nada"}); err == nil {
		t.Error("perfil inexistente foi aceito")
	}
}

func TestPartial(t *testing.T) {
	two := strings.Replace(minimal, "[{id: s, test: a.spec.ts}]", "[{id: s, test: a.spec.ts}, {id: t, test: b.spec.ts}]", 1)
	for name, c := range map[string]struct {
		yaml string
		o    Overrides
		want bool
	}{
		"tudo":               {two, Overrides{}, false},
		"perfil completo":    {two, Overrides{Profile: "release"}, false},
		"perfil rápido":      {two, Overrides{Profile: "quick"}, true},
		"um cenário de dois": {two, Overrides{Scenario: "s"}, true},
		"o único cenário":    {minimal, Overrides{Scenario: "s"}, false},
		"uma só transição":   {minimal, Overrides{Transition: "A-B"}, true},
	} {
		cfg, err := load(t, c.yaml, c.o)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Partial != c.want {
			t.Errorf("%s: parcial=%t", name, cfg.Partial)
		}
	}
}

func TestCritical(t *testing.T) {
	yaml := strings.Replace(minimal, "[{id: s, test: a.spec.ts}]", "[{id: s, test: a.spec.ts}, {id: extra, test: a.spec.ts, critical: false}]", 1)
	c, err := load(t, yaml, Overrides{})
	if err != nil || !c.Scenarios[0].Required() || c.Scenarios[1].Required() {
		t.Errorf("%v, %+v", err, c)
	}
	if c, _ = load(t, yaml, Overrides{Scenario: "extra"}); !c.Scenarios[0].Required() {
		t.Error("o cenário pedido pelo nome precisa valer para o código de saída")
	}
}

func TestInvalid(t *testing.T) {
	for want, yaml := range map[string]string{
		"field repetir not found": strings.Replace(minimal, "project: x", "project: x\nrepetir: 2", 1),
		"project é obrigatório":   strings.Replace(minimal, "project: x", "", 1),
		"versions.A é obrigat":    strings.Replace(minimal, "A: {", "B: {", 1),
		"escolha só um":           strings.Replace(minimal, "git: auto", "git: auto, image: x", 1),
		"port é obrigatória":      strings.Replace(minimal, "git: auto", "image: x", 1),
		"ref git inválida":        strings.Replace(minimal, "git: auto", `git: "--upload-pack=x"`, 1),
		"não é suportada":         strings.Replace(minimal, "id: s", "id: s, transitions: [B-A]", 1),
		"id deve usar":            strings.Replace(minimal, "id: s", "id: ../fora", 1),
		"informe start":           strings.Replace(minimal, "start: ./app, ", "", 1),
		"origin deve ser":         strings.Replace(minimal, "project: x", "project: x\norigin: https://app.test", 1),
		"perfil q: transição":     strings.Replace(minimal, "project: x", "project: x\nprofiles: {q: {transitions: [B-A]}}", 1),
		"precisa ser critical":    strings.Replace(minimal, "id: s", "id: s, critical: false", 1),
		"policy.allow aceita":     strings.Replace(minimal, "project: x", "project: x\npolicy: {allow: [FAIL]}", 1),
	} {
		if _, err := load(t, yaml, Overrides{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("esperado erro com %q, obtido: %v", want, err)
		}
	}
}
