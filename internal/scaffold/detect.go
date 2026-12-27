package scaffold

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Project é o que dá para saber de uma aplicação lendo os arquivos, sem executar nada.
type Project struct {
	Name   string
	Dir    string // pasta da aplicação, relativa à raiz do repositório; vazia na raiz
	Python bool   // os testes são em Python; senão, em Node

	Build   string
	Start   string
	Static  string
	Guessed bool // a forma de subir a aplicação é um palpite sem base nos arquivos

	Test      string // caminho do teste gerado, relativo a Dir
	Node      string // versão declarada pelo projeto
	PythonVer string

	WebServer string      // configuração do Playwright que também sobe a aplicação
	Deploys   []DeployJob // jobs que publicam ou implantam
}

type packageJSON struct {
	Name            string            `json:"name"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func (p packageJSON) has(name string) bool {
	return p.Dependencies[name] != "" || p.DevDependencies[name] != ""
}

// Detect reconhece a aplicação que está em root/dir. tests força a linguagem dos testes: node ou python.
func Detect(root, dir, name, tests string) (*Project, error) {
	app := filepath.Join(root, dir)
	if info, err := os.Stat(app); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("a pasta %s não existe", cmp.Or(dir, root))
	}
	hasNode := exists(app, "package.json")
	hasPython := slices.ContainsFunc([]string{"pyproject.toml", "requirements.txt", "setup.py", "Pipfile", "manage.py"},
		func(f string) bool { return exists(app, f) })
	p := &Project{Name: name, Dir: filepath.ToSlash(dir)}
	if p.Dir == "." {
		p.Dir = ""
	}
	switch tests {
	case "node":
	case "python":
		p.Python = true
	case "":
		// Um projeto Python costuma ter package.json só para o front-end; quem decide é onde o Playwright já está.
		p.Python = hasPython && !(hasNode && readPackage(app).has("@playwright/test"))
		if !hasNode && !hasPython {
			return nil, errors.New("não reconheci a linguagem do projeto; informe --tests node ou --tests python")
		}
	default:
		return nil, fmt.Errorf("--tests aceita node ou python, não %q", tests)
	}
	if hasPython {
		p.detectPython(app)
	} else {
		p.detectNode(root, app)
	}
	if p.Python {
		p.Test = "tests/test_releaselab.py"
	} else {
		p.testsInNode(app)
	}
	p.Node = declared(root, app, ".nvmrc", ".node-version")
	p.PythonVer = declared(root, app, ".python-version")
	p.Deploys = deployJobs(root)
	return p, nil
}

func (p *Project) detectNode(root, app string) {
	pkg, pm := readPackage(app), manager(root, app)
	if name := pkg.Name[strings.LastIndex(pkg.Name, "/")+1:]; name != "" {
		p.Name = name
	}
	p.Build = pm.install
	if pkg.Scripts["build"] != "" {
		p.Build += " && " + pm.name + " run build"
	}
	start := pkg.Scripts["start"]
	switch {
	// Os servidores de desenvolvimento não leem a variável PORT; o que vai ao ar é a pasta do build.
	case pkg.has("react-scripts"):
		p.Static = "build"
	case pkg.has("vite") && (start == "" || strings.Contains(start, "vite")):
		p.Static = "dist"
	case start != "":
		p.Start = pm.name + " start"
	default:
		p.Start, p.Guessed = "node server.js", true
	}
}

type packageManager struct{ name, install string }

func manager(root, app string) packageManager {
	for _, dir := range []string{app, root} {
		switch {
		case exists(dir, "pnpm-lock.yaml"):
			return packageManager{"pnpm", "pnpm install --frozen-lockfile"}
		case exists(dir, "yarn.lock"):
			return packageManager{"yarn", "yarn install --frozen-lockfile"}
		case exists(dir, "package-lock.json"):
			return packageManager{"npm", "npm ci"}
		}
	}
	return packageManager{"npm", "npm install --no-package-lock"}
}

func (p *Project) testsInNode(app string) {
	dir := "tests"
	for _, name := range []string{"playwright.config.ts", "playwright.config.js", "playwright.config.mjs", "playwright.config.cjs"} {
		raw, err := os.ReadFile(filepath.Join(app, name))
		if err != nil {
			continue
		}
		if m := testDir.FindSubmatch(raw); m != nil && filepath.IsLocal(string(m[1])) {
			dir = filepath.ToSlash(filepath.Clean(string(m[1])))
		}
		if strings.Contains(string(raw), "webServer") {
			p.WebServer = name
		}
		break
	}
	p.Test = strings.TrimPrefix(dir+"/releaselab.spec.ts", "./")
}

var testDir = regexp.MustCompile(`testDir:\s*['"]([^'"]+)['"]`)

var (
	fastAPI = regexp.MustCompile(`(?m)^(\w+)(?:\s*:\s*[\w.]+)?\s*=\s*(?:\w+\.)?FastAPI\(`)
	flask   = regexp.MustCompile(`(?m)^(\w+)(?:\s*:\s*[\w.]+)?\s*=\s*(?:\w+\.)?Flask\(`)
)

func (p *Project) detectPython(app string) {
	const bin = ".venv/bin/"
	deps := bin + "pip install -q ."
	if exists(app, "requirements.txt") {
		deps = bin + "pip install -q -r requirements.txt"
	} else if !exists(app, "pyproject.toml") && !exists(app, "setup.py") {
		deps = ""
	}
	p.Build = "python3 -m venv .venv"
	if deps != "" {
		p.Build += " && " + deps
	}
	if exists(app, "manage.py") {
		p.Start = bin + "python manage.py runserver --noreload 127.0.0.1:$PORT"
		return
	}
	for _, file := range pythonFiles(app) {
		raw, err := os.ReadFile(filepath.Join(app, file))
		if err != nil {
			continue
		}
		module := strings.ReplaceAll(strings.TrimSuffix(strings.TrimSuffix(file, ".py"), "/__init__"), "/", ".")
		if m := fastAPI.FindSubmatch(raw); m != nil {
			p.Start = bin + "uvicorn " + module + ":" + string(m[1]) + " --port $PORT"
			return
		}
		if m := flask.FindSubmatch(raw); m != nil {
			p.Start = bin + "flask --app " + module + ":" + string(m[1]) + " run --port $PORT"
			return
		}
	}
	p.Start, p.Guessed = bin+"python app.py", true
}

// pythonFiles lista os módulos em que a aplicação costuma ser criada, do mais raso ao mais fundo.
func pythonFiles(app string) (out []string) {
	const maxDepth, maxFiles = 3, 300
	filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(app, path)
		depth := strings.Count(rel, string(filepath.Separator)) + 1
		if d.IsDir() {
			name := d.Name()
			if rel != "." && (strings.HasPrefix(name, ".") || depth >= maxDepth ||
				slices.Contains([]string{"venv", "env", "node_modules", "tests", "test"}, name)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(rel, ".py") {
			out = append(out, filepath.ToSlash(rel))
		}
		if len(out) >= maxFiles {
			return filepath.SkipAll
		}
		return nil
	})
	slices.SortStableFunc(out, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	return out
}

func declared(root, app string, names ...string) string {
	for _, dir := range []string{app, root} {
		for _, name := range names {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			line, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
			if err == nil && versionPattern.MatchString(line) {
				return strings.TrimPrefix(line, "v")
			}
		}
	}
	return ""
}

var versionPattern = regexp.MustCompile(`^v?\d+(\.\d+){0,2}$`)

func readPackage(dir string) (pkg packageJSON) {
	if raw, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		_ = json.Unmarshal(raw, &pkg)
	}
	return pkg
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}
