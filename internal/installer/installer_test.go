package installer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var ctx = context.Background()

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// github cria um repositório "no GitHub", um clone dele e uma API que guarda o que foi pedido.
func github(t *testing.T) (origin, clone string, pulls *[]map[string]string) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "gitconfig")
	origin = filepath.Join(t.TempDir(), "origin.git")
	pulls = new([]map[string]string)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/dono/app/pulls" || r.Header.Get("Authorization") != "Bearer segredo" {
			t.Errorf("chamada inesperada: %s %s", r.Method, r.URL)
		}
		if r.Method == http.MethodPost {
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			*pulls = append(*pulls, in)
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"html_url":"https://github.com/dono/app/pull/1"}`)
			return
		}
		if len(*pulls) == 0 {
			io.WriteString(w, `[]`)
			return
		}
		io.WriteString(w, `[{"html_url":"https://github.com/dono/app/pull/1"}]`)
	}))
	t.Cleanup(api.Close)
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": config, "GIT_CONFIG_NOSYSTEM": "1", "GITHUB_API_URL": api.URL, "GITHUB_TOKEN": "segredo",
		"RELEASELAB_GITHUB_TOKEN": "", "GH_TOKEN": "", "GITHUB_SERVER_URL": "", "GITHUB_ACTIONS": "", "GITHUB_EVENT_PATH": "",
	} {
		t.Setenv(k, v)
	}
	write(t, config, "[user]\nname=Ana\nemail=ana@example.com\n[url \""+origin+"\"]\ninsteadOf=https://github.com/dono/app.git\n")

	seed := t.TempDir()
	sh(t, seed, "init", "-q", "-b", "main")
	write(t, filepath.Join(seed, "package.json"), `{"name":"loja","scripts":{"start":"node server.js"}}`)
	sh(t, seed, "add", ".")
	sh(t, seed, "commit", "-qm", "inicio")
	sh(t, seed, "clone", "-q", "--bare", seed, origin)
	clone = filepath.Join(t.TempDir(), "clone")
	sh(t, seed, "clone", "-q", "https://github.com/dono/app.git", clone)
	return origin, clone, pulls
}

func install(t *testing.T, dir string) (*Plan, *Result) {
	t.Helper()
	p, err := Prepare(ctx, Options{Dir: dir, Branch: "releaselab/instalar"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if len(p.Create) == 0 {
		return p, nil
	}
	r, err := p.Apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return p, r
}

func TestInstallOpensPullRequest(t *testing.T) {
	origin, clone, pulls := github(t)
	write(t, filepath.Join(clone, "package.json"), `{"name":"em andamento"}`)
	head := sh(t, clone, "rev-parse", "HEAD")
	base := sh(t, origin, "rev-parse", "main")

	plan, result := install(t, clone)
	if !result.Opened || result.URL != "https://github.com/dono/app/pull/1" || plan.Repo != "dono/app" {
		t.Fatalf("%+v %+v", plan, result)
	}
	files := sh(t, origin, "diff", "--name-only", "main", "releaselab/instalar")
	if files != ".github/workflows/releaselab.yml\nreleaselab.yml\ntests/releaselab.spec.ts" {
		t.Errorf("arquivos enviados:\n%s", files)
	}
	if who := sh(t, origin, "log", "-1", "--format=%an <%ae>", "releaselab/instalar"); who != "Ana <ana@example.com>" {
		t.Errorf("autoria: %s", who)
	}
	if got := (*pulls)[0]; got["base"] != "main" || got["head"] != "releaselab/instalar" || !strings.Contains(got["body"], "needs: transicao") {
		t.Errorf("%+v", got)
	}

	// Nada do que é da pessoa mudou.
	if sh(t, origin, "rev-parse", "main") != base || sh(t, clone, "rev-parse", "HEAD") != head {
		t.Error("a branch principal foi alterada")
	}
	if got := sh(t, clone, "status", "--porcelain"); got != "M package.json" {
		t.Errorf("a pasta de trabalho mudou:\n%s", got)
	}
	if n := strings.Count(sh(t, clone, "worktree", "list"), "\n"); n != 0 || sh(t, clone, "branch", "--list", "releaselab/*") != "" {
		t.Error("sobrou um worktree ou uma branch local")
	}

	// Rodar de novo encontra o mesmo pull request; depois do merge, não há o que fazer.
	if _, again := install(t, clone); !again.Opened || len(*pulls) != 1 {
		t.Errorf("%+v, %d pull requests", again, len(*pulls))
	}
	sh(t, origin, "update-ref", "refs/heads/main", "releaselab/instalar")
	if done, _ := install(t, clone); len(done.Create) != 0 || len(done.Keep) != 3 {
		t.Errorf("criar %d, manter %d", len(done.Create), len(done.Keep))
	}
}

func TestInstallSendsWhatThePersonPrepared(t *testing.T) {
	origin, clone, _ := github(t)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("PATH", gitOnly(t))
	write(t, filepath.Join(clone, "releaselab.yml"), "project: loja\nversions: {A: {git: auto}, B: {}}\napp: {start: npm start}\nplaywright: {dir: e2e}\n"+
		"scenarios: [{id: compra, test: compra.spec.ts}]\n")
	if _, err := Prepare(ctx, Options{Dir: clone, Branch: "x"}); err == nil || !strings.Contains(err.Error(), "e2e/compra.spec.ts") {
		t.Fatalf("o teste declarado não existe: %v", err)
	}
	write(t, filepath.Join(clone, "e2e", "compra.spec.ts"), "// meu teste")

	_, result := install(t, clone)
	if result.Opened || result.URL != "https://github.com/dono/app/compare/main...releaselab/instalar?expand=1" {
		t.Errorf("sem token, a pessoa abre pelo site: %+v", result)
	}
	files := sh(t, origin, "diff", "--name-only", "main", "releaselab/instalar")
	if files != ".github/workflows/releaselab.yml\ne2e/compra.spec.ts\nreleaselab.yml" {
		t.Errorf("arquivos enviados:\n%s", files)
	}
	if got := sh(t, origin, "show", "releaselab/instalar:e2e/compra.spec.ts"); got != "// meu teste" {
		t.Error(got)
	}
}

func TestInstallNeedsTheApplicationOnGitHub(t *testing.T) {
	_, clone, _ := github(t)
	write(t, filepath.Join(clone, "apps", "nova", "package.json"), "{}")
	_, err := Prepare(ctx, Options{Dir: filepath.Join(clone, "apps", "nova"), Branch: "x"})
	if err == nil || !strings.Contains(err.Error(), "apps/nova ainda não está na branch main do GitHub") {
		t.Errorf("a pasta existe só na máquina, e o erro precisa dizer isso: %v", err)
	}
}

// gitOnly monta um PATH sem o gh, para não usar a credencial de quem roda os testes.
func gitOnly(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"git", "sh"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestHooksNeverReplaceExistingOnes(t *testing.T) {
	_, clone, _ := github(t)
	own := filepath.Join(clone, ".git", "hooks", "pre-push")
	write(t, own, "#!/bin/sh\necho meu\n")
	hooks, managed, err := InstallHooks(ctx, clone, "releaselab.yml")
	if err != nil || managed != "" || !hooks[0].Created || hooks[1].Created {
		t.Fatalf("%+v %q %v", hooks, managed, err)
	}
	if raw, _ := os.ReadFile(own); string(raw) != "#!/bin/sh\necho meu\n" {
		t.Error("o hook da pessoa foi alterado")
	}

	// Sem o comando instalado, o hook avisa e não impede o commit.
	t.Setenv("PATH", gitOnly(t))
	write(t, filepath.Join(clone, "novo.txt"), "x")
	sh(t, clone, "add", "novo.txt")
	if out := sh(t, clone, "commit", "-qm", "novo"); !strings.Contains(out, "releaselab não encontrado") {
		t.Errorf("%q", out)
	}

	sh(t, clone, "config", "core.hooksPath", ".husky/_")
	if hooks, managed, err := InstallHooks(ctx, clone, "releaselab.yml"); err != nil || managed != ".husky/_" || hooks[0].Created {
		t.Errorf("%+v %q %v", hooks, managed, err)
	}
}
