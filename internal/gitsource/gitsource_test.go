package gitsource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var ctx = context.Background()

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "add", ".")
	sh(t, dir, "commit", "-qm", content)
	return sh(t, dir, "rev-parse", "HEAD")
}

// setup cria um "GitHub" com três commits e um clone que ainda não viu o último.
func setup(t *testing.T) (origin, clone string, shas []string) {
	t.Helper()
	for _, k := range []string{"GITHUB_ACTIONS", "GITHUB_EVENT_PATH", "GITHUB_REF_TYPE", "GITHUB_REF_NAME", "GITHUB_HEAD_REF",
		"RELEASELAB_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "GITHUB_API_URL", "GITHUB_SERVER_URL"} {
		t.Setenv(k, "")
	}
	origin, clone = filepath.Join(t.TempDir(), "origin"), filepath.Join(t.TempDir(), "clone")
	os.MkdirAll(origin, 0o755)
	sh(t, origin, "init", "-q", "-b", "main")
	shas = append(shas, commit(t, origin, "um"))
	sh(t, origin, "tag", "v1.0")
	shas = append(shas, commit(t, origin, "dois"))
	sh(t, origin, "clone", "-q", origin, clone)
	shas = append(shas, commit(t, origin, "tres"))
	return origin, clone, shas
}

func checkout(t *testing.T, s *Source, ref string) *Checkout {
	t.Helper()
	c, err := s.Checkout(ctx, ref, filepath.Join(t.TempDir(), "wt"))
	if err != nil {
		t.Fatalf("%s: %v", ref, err)
	}
	return c
}

func TestCheckoutPullsFromRemoteWithoutTouchingWorkingTree(t *testing.T) {
	_, clone, shas := setup(t)
	os.WriteFile(filepath.Join(clone, "app.txt"), []byte("não commitado"), 0o644)
	s, err := Local(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{
		"main": shas[2], "origin/main": shas[2], "v1.0": shas[0], shas[1]: shas[1], "base": shas[2], "auto": shas[2],
	} {
		c := checkout(t, s, ref)
		if c.SHA != want {
			t.Errorf("%s resolveu para %s, esperado %s", ref, c.SHA, want)
		}
		if err := c.Remove(ctx); err != nil {
			t.Error(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(clone, "app.txt")); string(b) != "não commitado" {
		t.Error("a pasta de trabalho foi alterada")
	}
	if n := strings.Count(sh(t, clone, "worktree", "list"), "\n"); n != 0 {
		t.Errorf("sobraram %d worktrees", n)
	}
	if sh(t, clone, "rev-parse", "--is-shallow-repository") != "false" {
		t.Error("o clone completo ficou truncado")
	}
}

func TestOfflineFallsBackToLocalCopy(t *testing.T) {
	origin, clone, shas := setup(t)
	os.RemoveAll(origin)
	s, _ := Local(ctx, clone)
	c := checkout(t, s, "main")
	if c.SHA != shas[1] || !strings.Contains(c.Notice, "cópia local") {
		t.Errorf("SHA %s, aviso %q", c.SHA, c.Notice)
	}
	if _, err := s.Checkout(ctx, "nao-existe", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("ref inexistente foi aceita")
	}
}

func TestBaseFromGitHubEvent(t *testing.T) {
	_, clone, shas := setup(t)
	s, _ := Local(ctx, clone)
	event := filepath.Join(t.TempDir(), "event.json")
	t.Setenv("GITHUB_EVENT_PATH", event)
	for name, c := range map[string]struct{ json, want string }{
		"pull request":       {`{"pull_request":{"base":{"sha":"` + shas[0] + `","ref":"main"}}}`, shas[0]},
		"push":               {`{"before":"` + shas[1] + `"}`, shas[1]},
		"merge queue":        {`{"merge_group":{"base_sha":"` + shas[1] + `","base_ref":"refs/heads/main"}}`, shas[1]},
		"branch nova":        {`{"before":"` + strings.Repeat("0", 40) + `"}`, shas[2]},
		"push com reescrita": {`{"before":"` + strings.Repeat("a", 40) + `"}`, shas[2]},
	} {
		os.WriteFile(event, []byte(c.json), 0o644)
		if got := checkout(t, s, "base"); got.SHA != c.want {
			t.Errorf("%s: %s, esperado %s", name, got.SHA, c.want)
		}
	}
}

// github responde como a API: cada rota tem um corpo, e o que não está no mapa é 404.
func github(t *testing.T, routes map[string]string) *Source {
	t.Helper()
	origin, _, _ := setup(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer segredo" {
			t.Errorf("requisição sem credencial: %s", r.URL)
		}
		path := strings.TrimPrefix(r.URL.Path, "/repos/dono/app")
		if env := r.URL.Query().Get("environment"); env != "" {
			path += "?" + env
		}
		body, ok := routes[path]
		if status, err := strconv.Atoi(body); err == nil {
			w.WriteHeader(status)
		} else if !ok {
			w.WriteHeader(404)
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	t.Setenv("GITHUB_API_URL", api.URL)
	t.Setenv("GITHUB_TOKEN", "segredo")
	s, err := remote(ctx, "file://"+origin, "dono/app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func shaOf(t *testing.T, s *Source, ref string) string { t.Helper(); return checkout(t, s, ref).SHA }

func TestAutoPrefersWhatIsRunning(t *testing.T) {
	routes := map[string]string{"/releases/latest": `{"tag_name":"v1.0"}`}
	s := github(t, routes)
	first, last := shaOf(t, s, "v1.0"), shaOf(t, s, "main")

	if c := checkout(t, s, "auto"); c.SHA != first || c.Label != "v1.0" {
		t.Errorf("sem deploys, auto deveria usar a release: %+v", c)
	}
	routes["/deployments?production"] = "403"
	if c := checkout(t, s, "auto"); c.SHA != first || !strings.Contains(c.Notice, "deployments: read") {
		t.Errorf("a falta de permissão deveria aparecer no aviso: %+v", c)
	}
	// O deploy mais novo falhou: no ar está o anterior.
	routes["/deployments?production"] = `[{"id":2,"sha":"` + first + `","ref":"v1.0"},{"id":1,"sha":"` + last + `","ref":"main"}]`
	routes["/deployments/2/statuses"] = `[{"state":"failure"}]`
	routes["/deployments/1/statuses"] = `[{"state":"success"}]`
	for _, ref := range []string{"auto", "deployed"} {
		if c := checkout(t, s, ref); c.SHA != last || c.Label != "main" || !strings.Contains(c.Notice, "deploy em production") {
			t.Errorf("%s: %+v", ref, c)
		}
	}
	if _, err := s.Checkout(ctx, "deployed:staging", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("um ambiente sem deploys deveria falhar")
	}
	delete(routes, "/deployments?production")
	delete(routes, "/releases/latest")
	if c := checkout(t, s, "auto"); c.SHA != last || !strings.Contains(c.Notice, "branch padrão") {
		t.Errorf("sem deploy e sem release, auto deveria usar a base: %+v", c)
	}
	if _, err := s.Checkout(ctx, "latest-release", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("latest-release sem release deveria falhar")
	}
	for _, route := range []string{"/deployments?production", "/releases/latest"} {
		routes[route] = "500"
		if _, err := s.Checkout(ctx, "auto", filepath.Join(t.TempDir(), "x")); err == nil {
			t.Errorf("%s: erro da API não pode trocar a versão em silêncio", route)
		}
		delete(routes, route)
	}
}

// Ao publicar v2.0, a comparação é com o que veio antes, e não com ela mesma.
func TestCandidateIsNotItsOwnBaseline(t *testing.T) {
	routes := map[string]string{
		"/releases/latest": `{"tag_name":"v2.0"}`,
		"/releases":        `[{"tag_name":"v2.0"},{"tag_name":"v2.0-rc","prerelease":true},{"tag_name":"v1.0"}]`,
	}
	s := github(t, routes)
	first, last := shaOf(t, s, "v1.0"), shaOf(t, s, "main")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REF_TYPE", "tag")
	t.Setenv("GITHUB_REF_NAME", "v2.0")
	t.Setenv("GITHUB_SHA", last)
	if c := checkout(t, s, "auto"); c.SHA != first || c.Label != "v1.0" {
		t.Errorf("release: %+v", c)
	}
	routes["/deployments?production"] = `[{"id":2,"sha":"` + last + `","ref":"v2.0"},{"id":1,"sha":"` + first + `","ref":"v1.0"}]`
	routes["/deployments/1/statuses"] = `[{"state":"inactive"}]`
	if c := checkout(t, s, "auto"); c.SHA != first || !strings.Contains(c.Notice, "deploy") {
		t.Errorf("deploy: %+v", c)
	}
}

func TestDescribe(t *testing.T) {
	_, clone, shas := setup(t)
	if branch, sha := Describe(ctx, clone); branch != "main" || sha != shas[1] {
		t.Errorf("%q, %q", branch, sha)
	}
	sh(t, clone, "checkout", "-q", "--detach")
	t.Setenv("GITHUB_HEAD_REF", "minha-branch")
	if branch, sha := Describe(ctx, clone); branch != "minha-branch" || sha != shas[1] {
		t.Errorf("no CI: %q, %q", branch, sha)
	}
	os.WriteFile(filepath.Join(clone, "app.txt"), []byte("mudou"), 0o644)
	if _, sha := Describe(ctx, clone); sha != "" {
		t.Error("com alterações locais, o commit não descreve o código")
	}
}

func TestSlugFromRemote(t *testing.T) {
	t.Setenv("GITHUB_SERVER_URL", "")
	for in, want := range map[string]string{
		"https://github.com/dono/app.git": "dono/app", "https://github.com/dono/app": "dono/app",
		"git@github.com:dono/app.git": "dono/app", "https://x:y@github.com/dono/my.app.git": "dono/my.app",
		"https://gitlab.com/dono/app": "", "/tmp/origin": "",
	} {
		if got := slugFromRemote(in); got != want {
			t.Errorf("%s: %q, esperado %q", in, got, want)
		}
	}
}
