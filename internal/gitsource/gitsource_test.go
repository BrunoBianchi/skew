package gitsource

import (
	"context"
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
	for _, k := range []string{"GITHUB_EVENT_PATH", "GITHUB_TOKEN", "GH_TOKEN", "GITHUB_API_URL", "GITHUB_SERVER_URL"} {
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
		"branch nova":        {`{"before":"` + strings.Repeat("0", 40) + `"}`, shas[2]},
		"push com reescrita": {`{"before":"` + strings.Repeat("a", 40) + `"}`, shas[2]},
	} {
		os.WriteFile(event, []byte(c.json), 0o644)
		if got := checkout(t, s, "base"); got.SHA != c.want {
			t.Errorf("%s: %s, esperado %s", name, got.SHA, c.want)
		}
	}
}

func TestLatestReleaseFromShallowRemote(t *testing.T) {
	origin, _, shas := setup(t)
	status, body := 200, `{"tag_name":"v1.0"}`
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/dono/app/releases/latest" || r.Header.Get("Authorization") != "Bearer segredo" {
			t.Errorf("requisição inesperada: %s", r.URL.Path)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer api.Close()
	t.Setenv("GITHUB_API_URL", api.URL)
	t.Setenv("GITHUB_TOKEN", "segredo")
	s, err := remote(ctx, "file://"+origin, "dono/app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"auto", "latest-release"} {
		if c := checkout(t, s, ref); c.SHA != shas[0] || !strings.Contains(c.Notice, "v1.0") {
			t.Errorf("%s: %+v", ref, c)
		}
	}
	status, body = 404, "{}"
	if c := checkout(t, s, "auto"); c.SHA != shas[2] {
		t.Errorf("sem release, auto deveria usar a branch padrão: %+v", c)
	}
	if _, err := s.Checkout(ctx, "latest-release", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("latest-release sem release deveria falhar")
	}
	status = 500
	if _, err := s.Checkout(ctx, "auto", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("erro da API não pode trocar a versão em silêncio")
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
