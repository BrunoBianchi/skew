package scaffold

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/BrunoBianchi/skew/internal/config"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDetect(t *testing.T) {
	const playwright = `"devDependencies":{"@playwright/test":"1.63.0"}`
	for name, c := range map[string]struct {
		files map[string]string
		dir   string
		tests string
		want  Project
	}{
		"SPA com Vite": {
			files: map[string]string{
				"package.json":      `{"name":"@loja/web","scripts":{"build":"vite build","start":"vite"},"dependencies":{"vite":"6"},` + playwright + `}`,
				"package-lock.json": "{}", ".nvmrc": "v22\n",
				"playwright.config.ts": `export default { testDir: './e2e', webServer: { command: 'x' } }`,
			},
			want: Project{Name: "web", Build: "npm ci && npm run build", Static: "dist", Test: "e2e/releaselab.spec.ts",
				Node: "22", WebServer: "playwright.config.ts"},
		},
		"Next com pnpm em um monorepo": {
			files: map[string]string{
				"pnpm-lock.yaml":        "",
				"apps/web/package.json": `{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"15"}}`,
			},
			dir: "apps/web",
			want: Project{Name: "app", Dir: "apps/web", Build: "pnpm install --frozen-lockfile && pnpm run build",
				Start: "pnpm start", Test: "tests/releaselab.spec.ts"},
		},
		"FastAPI com front-end no mesmo repositório": {
			files: map[string]string{
				"requirements.txt": "fastapi\nuvicorn\npytest-playwright\n", "package.json": `{"dependencies":{"vite":"6"}}`,
				"api/main.py": "from fastapi import FastAPI\n\napp = FastAPI(title='x')\n", ".python-version": "3.13\n",
			},
			want: Project{Name: "app", Python: true, Build: "python3 -m venv .venv && .venv/bin/pip install -q -r requirements.txt",
				Start: ".venv/bin/uvicorn api.main:app --port $PORT", Test: "tests/test_releaselab.py", PythonVer: "3.13"},
		},
		"Flask em um pacote": {
			files: map[string]string{
				"pyproject.toml": "[project]\nname='x'\n", "loja/__init__.py": "import flask\nweb = flask.Flask(__name__)\n",
				"tests/app.py": "app = Flask('outro')\n",
			},
			want: Project{Name: "app", Python: true, Build: "python3 -m venv .venv && .venv/bin/pip install -q .",
				Start: ".venv/bin/flask --app loja:web run --port $PORT", Test: "tests/test_releaselab.py"},
		},
		"Django testado em Node": {
			files: map[string]string{"manage.py": "", "requirements.txt": "django", "package.json": `{` + playwright + `}`, "package-lock.json": "{}"},
			want: Project{Name: "app", Build: "python3 -m venv .venv && .venv/bin/pip install -q -r requirements.txt",
				Start: ".venv/bin/python manage.py runserver --noreload 127.0.0.1:$PORT", Test: "tests/releaselab.spec.ts"},
		},
		"Go com testes em Python": {
			files: map[string]string{"go.mod": "module x\n"}, tests: "python",
			want: Project{Name: "app", Python: true, Build: "npm install --no-package-lock", Start: "node server.js", Guessed: true,
				Test: "tests/test_releaselab.py"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := tree(t, c.files)
			got, err := Detect(root, c.dir, "app", c.tests)
			if err != nil {
				t.Fatal(err)
			}
			got.Deploys = nil
			if !equal(*got, c.want) {
				t.Errorf("\ntenho %+v\nquero %+v", *got, c.want)
			}
		})
	}
	if _, err := Detect(tree(t, map[string]string{"go.mod": ""}), "", "app", ""); err == nil {
		t.Error("sem linguagem reconhecida, é preciso perguntar")
	}
	if _, err := Detect(t.TempDir(), "", "app", "ruby"); err == nil {
		t.Error("ruby foi aceito")
	}
}

func equal(a, b Project) bool {
	a.Deploys, b.Deploys = nil, nil
	return slices.EqualFunc([]Project{a}, []Project{b}, func(x, y Project) bool {
		return x.Name == y.Name && x.Dir == y.Dir && x.Python == y.Python && x.Build == y.Build && x.Start == y.Start &&
			x.Static == y.Static && x.Guessed == y.Guessed && x.Test == y.Test &&
			x.Node == y.Node && x.PythonVer == y.PythonVer && x.WebServer == y.WebServer
	})
}

// Os arquivos gerados precisam ser aceitos por quem vai lê-los.
func TestGeneratedFiles(t *testing.T) {
	root := tree(t, map[string]string{
		"loja/package.json":            `{"name":"loja: web","scripts":{"start":"node server.js"}}`,
		".github/workflows/deploy.yml": "jobs:\n  site:\n    environment: { name: production }\n    steps: []\n  publicar-npm:\n    steps: []\n  lint:\n    steps: []\n",
	})
	p, err := Detect(root, "loja", "x", "")
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.Files(Options{Claude: true, Diagnose: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(root, files); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(root, "loja", "releaselab.yml"), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Project != "loja: web" || cfg.Versions["A"].Git != "auto" || cfg.Versions["B"].Start != "npm start" {
		t.Errorf("%+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(root, "loja", cfg.Scenarios[0].Test)); err != nil {
		t.Error(err)
	}
	for _, f := range files {
		if strings.Contains(f.Content, "[[") {
			t.Errorf("%s: sobrou marcação do modelo", f.Path)
		}
	}

	var w struct {
		Jobs map[string]struct {
			With    map[string]any
			Secrets map[string]string
		}
	}
	if err := yaml.Unmarshal([]byte(files[2].Content), &w); err != nil {
		t.Fatal(err)
	}
	job := w.Jobs["transicao"]
	if job.With["config"] != "loja/releaselab.yml" || job.With["tests-directory"] != "loja" || job.With["diagnose"] != true ||
		job.Secrets["anthropic-api-key"] == "" {
		t.Errorf("%+v", job)
	}

	// O workflow instalado só pode pedir o que o workflow reutilizável declara; o GitHub recusa o resto.
	raw, err := os.ReadFile("../../.github/workflows/transition.yml")
	if err != nil {
		t.Fatal(err)
	}
	var called struct {
		On struct {
			Call struct{ Inputs, Secrets map[string]any } `yaml:"workflow_call"`
		}
	}
	if err := yaml.Unmarshal(raw, &called); err != nil {
		t.Fatal(err)
	}
	for name := range job.With {
		if called.On.Call.Inputs[name] == nil {
			t.Errorf("transition.yml não tem a entrada %s", name)
		}
	}
	for name := range job.Secrets {
		if called.On.Call.Secrets[name] == nil {
			t.Errorf("transition.yml não declara o segredo %s", name)
		}
	}

	_, body, err := p.PullRequest(Options{ToolRef: "main"}, files[:2], files[2:])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`site`, em `.github/workflows/deploy.yml` (ambiente `production`)", "- `publicar-npm`", "  site:\n    needs: transicao"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q em:\n%s", want, body)
		}
	}
	if strings.Contains(body, "- `lint`") {
		t.Error("lint não publica nada")
	}

	missing, existing, err := Missing(root, files)
	if err != nil || len(missing) != 0 || len(existing) != len(files) {
		t.Errorf("%v %v %v", missing, existing, err)
	}
	if Write(root, files) == nil {
		t.Error("um arquivo existente foi sobrescrito")
	}
}
