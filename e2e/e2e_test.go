// Package e2e executa o binário contra aplicações e um navegador reais.
// Requer RELEASELAB_E2E=1, npm ci em examples/ e, em examples/agenda, um .venv com requirements.txt instalado.
package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

var bin string

func TestMain(m *testing.M) {
	if os.Getenv("RELEASELAB_E2E") == "" {
		os.Exit(0)
	}
	dir, err := os.MkdirTemp("", "releaselab-e2e-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "releaselab")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/releaselab").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	// O evento do CI que roda este teste não pode influenciar a escolha da versão A.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GITHUB_") && !strings.HasPrefix(kv, "GH_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	return cmd
}

func releaselab(t *testing.T, dir string, args ...string) (*report.Report, string, int) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "report")
	cmd := command(dir, append([]string{"run", "--out", out}, args...)...)
	log, _ := cmd.CombinedOutput()
	t.Logf("%s", log)
	raw, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		return nil, out, cmd.ProcessState.ExitCode()
	}
	var r report.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return &r, out, cmd.ProcessState.ExitCode()
}

func TestExamples(t *testing.T) {
	// O Vite recusa dois builds simultâneos no mesmo projeto.
	var vite sync.Mutex
	for _, c := range []struct {
		config     string
		want       verdict.Status
		code       int
		divergence string
	}{
		{"vite-skew/releaselab.yml", verdict.TransitionRegression, 1, "GET /assets/relatorios-"},
		{"vite-skew/releaselab.corrigido.yml", verdict.Pass, 0, ""},
		{"estoque/releaselab.yml", verdict.TransitionRegression, 1, "POST /api/orders → HTTP 400"},
		{"estoque/releaselab.corrigido.yml", verdict.Pass, 0, ""},
		{"agenda/releaselab.yml", verdict.TransitionRegression, 1, "POST /consultas → HTTP 401"},
		{"agenda/releaselab.corrigido.yml", verdict.Pass, 0, ""},
	} {
		t.Run(c.config, func(t *testing.T) {
			t.Parallel()
			if strings.HasPrefix(c.config, "vite-skew/") {
				vite.Lock()
				defer vite.Unlock()
			}
			r, out, code := releaselab(t, "../examples", "-c", c.config)
			if r == nil {
				t.Fatal("nenhum relatório foi gerado")
			}
			if r.Verdict != c.want || code != c.code {
				t.Fatalf("veredito %s, código %d; esperado %s, %d", r.Verdict, code, c.want, c.code)
			}
			s := r.Scenarios[0]
			if (s.Divergence != nil) != (c.divergence != "") ||
				s.Divergence != nil && !strings.HasPrefix(report.Describe(s.Divergence.Event), c.divergence) {
				t.Errorf("divergência inesperada: %+v", s.Divergence)
			}
			for _, cell := range s.Cells {
				for _, run := range cell.Runs {
					var kinds []string
					for _, e := range run.Evidence {
						kinds = append(kinds, e.Name)
						if _, err := os.Stat(filepath.Join(out, e.Path)); err != nil {
							t.Errorf("evidência citada não existe: %s", e.Path)
						}
					}
					for _, want := range []string{"Antes da troca", "Fim da jornada", "Trace do Playwright"} {
						if !slices.Contains(kinds, want) {
							t.Errorf("%s sem %q: %v", cell.Transition, want, kinds)
						}
					}
				}
			}
		})
	}
}

// repo monta uma aplicação cujo remoto tem a versão antiga e cuja pasta tem a nova.
func repo(t *testing.T, candidate, spec string) string {
	t.Helper()
	root := t.TempDir()
	origin, clone := filepath.Join(root, "origin"), filepath.Join(root, "clone")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	copyFile := func(from, to string) {
		t.Helper()
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(to), 0o755)
		if err := os.WriteFile(to, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyFile("../examples/estoque/v1/server.js", filepath.Join(origin, "loja/server.js"))
	git(origin, "init", "-q", "-b", "main")
	git(origin, "add", ".")
	git(origin, "commit", "-qm", "2.3.0")
	git(root, "clone", "-q", origin, clone)

	app := filepath.Join(clone, "loja")
	if candidate != "" {
		copyFile("../examples/estoque/"+candidate+"/server.js", filepath.Join(app, "server.js"))
	}
	copyFile("../examples/playwright.config.ts", filepath.Join(app, "playwright.config.ts"))
	os.MkdirAll(filepath.Join(app, "tests"), 0o755)
	os.WriteFile(filepath.Join(app, "tests/a.spec.ts"), []byte(spec), 0o644)
	examples, _ := filepath.Abs("../examples")
	os.MkdirAll(filepath.Join(app, "node_modules/@playwright"), 0o755)
	os.MkdirAll(filepath.Join(app, "node_modules/.bin"), 0o755)
	for _, p := range []string{"@playwright/test", "playwright", "playwright-core", ".bin/playwright"} {
		if err := os.Symlink(filepath.Join(examples, "node_modules", p), filepath.Join(app, "node_modules", p)); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(app, "releaselab.yml"), []byte(`
project: loja
app: {start: node server.js, health: /, health_timeout: 5s}
versions:
  A: {git: auto}
probes:
  totalDePedidos: {http: /api/orders/total, field: total}
scenarios:
  - {id: s, test: tests/a.spec.ts}
`), 0o644)
	return app
}

func TestVersionAIsPulledFromGit(t *testing.T) {
	t.Parallel()
	spec, err := os.ReadFile("../examples/tests/pedido.spec.ts")
	if err != nil {
		t.Fatal(err)
	}
	app := repo(t, "v2", string(spec))
	r, _, code := releaselab(t, app)
	if r == nil || r.Verdict != verdict.TransitionRegression || code != 1 {
		t.Fatalf("código %d, relatório %+v", code, r)
	}
	if a := r.Versions["A"]; a.Source != "git" || len(a.ID) != 40 || !strings.Contains(r.Scenarios[0].Reproduce, "--a "+a.ID) {
		t.Errorf("versão A não identificada: %+v, %s", a, r.Scenarios[0].Reproduce)
	}
}

// Um teste verde que não exercita a troca não pode aprovar a entrega.
func TestInconclusive(t *testing.T) {
	header := "import { test, expect } from 'releaselab/playwright';\n"
	for name, c := range map[string]struct{ candidate, spec, reason string }{
		"sem switchTo": {"v2", header + `test('x', async ({ page, release }) => { await page.goto('/'); });`, "sem chamar release.switchTo"},
		"sem fixture":  {"v2", `import { test } from '@playwright/test'; test('x', async () => {});`, "não usa a fixture release"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _, code := releaselab(t, repo(t, c.candidate, c.spec))
			if r == nil || r.Verdict != verdict.Inconclusive || code != verdict.ExitInconclusive {
				t.Fatalf("código %d, relatório %+v", code, r)
			}
			if got := r.Scenarios[0].Cells[0].Runs[0].Error; !strings.Contains(got, c.reason) {
				t.Errorf("motivo: %q", got)
			}
		})
	}
	t.Run("B não sobe", func(t *testing.T) {
		t.Parallel()
		app := repo(t, "", header+`test('x', async ({ page, release }) => { await page.goto('/'); await release.switchTo('B'); });`)
		os.WriteFile(filepath.Join(app, "server.js"), []byte("process.exit(1)"), 0o644)
		r, _, code := releaselab(t, app)
		if r == nil || r.Verdict != verdict.Inconclusive || code != verdict.ExitInconclusive {
			t.Fatalf("código %d, relatório %+v", code, r)
		}
		if got := r.Scenarios[0].Cells[2].Runs[0].Error; !strings.Contains(got, "versão B não ficou pronta") {
			t.Errorf("motivo: %q", got)
		}
	})
}

// O limite do perfil interrompe os testes, mas o relatório sai e diz o que faltou.
func TestProfileTimeLimit(t *testing.T) {
	t.Parallel()
	app := repo(t, "v2", "import { test } from 'releaselab/playwright';\n"+
		`test('x', async ({ page, release }) => { await page.goto('/'); await page.waitForTimeout(60_000); });`)
	yml := filepath.Join(app, "releaselab.yml")
	raw, _ := os.ReadFile(yml)
	os.WriteFile(yml, append(raw, "profiles: {quick: {max_duration: 4s}}\n"...), 0o644)
	r, _, code := releaselab(t, app, "--profile", "quick")
	if r == nil || r.Verdict != verdict.Inconclusive || code != verdict.ExitInconclusive || r.Profile != "quick" {
		t.Fatalf("código %d, relatório %+v", code, r)
	}
	if cells := r.Scenarios[0].Cells; len(cells) != 1 || !strings.Contains(cells[0].Runs[0].Error, "limite de 4s do perfil quick") {
		t.Errorf("%+v", cells)
	}
}
