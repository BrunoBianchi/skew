package launcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/config"
)

func TestSPA(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("app"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.js"), []byte("js"), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(dir), "segredo.txt"), []byte("x"), 0o644)
	for path, want := range map[string]int{
		"/": 200, "/relatorios/2": 200, "/a.js": 200, "/assets/antigo-abc.js": 404, "/../segredo.txt": 404,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/", nil)
		req.URL.Path = path
		spa(dir).ServeHTTP(rec, req)
		if rec.Code != want && !(path == "/../segredo.txt" && rec.Code >= 400) {
			t.Errorf("%s: HTTP %d, esperado %d", path, rec.Code, want)
		}
	}
}

func version(start string) *Version {
	return &Version{Name: "A", Dir: ".", Spec: config.Version{Start: start, HealthTimeout: 2 * time.Second}}
}

func TestProcessThatExitsFailsFast(t *testing.T) {
	begin := time.Now()
	_, err := version("exit 1").Start(context.Background(), RunEnv{Log: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "terminou antes") || time.Since(begin) > time.Second {
		t.Errorf("erro %v em %s", err, time.Since(begin))
	}
}

func TestHealthTimeout(t *testing.T) {
	v := version("sleep 30")
	v.Spec.HealthTimeout = 300 * time.Millisecond
	if _, err := v.Start(context.Background(), RunEnv{Log: io.Discard}); err == nil || !strings.Contains(err.Error(), "health check") {
		t.Errorf("erro inesperado: %v", err)
	}
}

func TestStopKillsGrandchildren(t *testing.T) {
	// O servidor é neto do runner: o shell intermediário não pode deixá-lo órfão.
	v := version(`node -e "require('http').createServer((q,s)=>s.end(process.env.GITHUB_TOKEN||'limpo')).listen(process.env.PORT)" & wait`)
	v.Spec.HealthTimeout = 10 * time.Second
	t.Setenv("GITHUB_TOKEN", "segredo")
	inst, err := v.Start(context.Background(), RunEnv{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(inst.URL.String())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "limpo" {
		t.Errorf("o token do CI chegou à aplicação: %s", body)
	}
	inst.Stop()
	if res, err := http.Get(inst.URL.String()); err == nil {
		res.Body.Close()
		t.Error("o servidor continuou no ar depois de Stop")
	}
}

func TestShellCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	err := Shell(ctx, "sleep 30 & sleep 30", t.TempDir(), nil, io.Discard)
	if err == nil || time.Since(begin) > 3*time.Second {
		t.Errorf("erro %v em %s", err, time.Since(begin))
	}
	if err := Shell(context.Background(), fmt.Sprintf("test -d %q", t.TempDir()), ".", nil, io.Discard); err != nil {
		t.Error(err)
	}
}

func TestRegistryDigest(t *testing.T) {
	known := []string{"loja/web@sha256:aa", "ghcr.io/loja/web@sha256:bb", "nginx@sha256:cc", "localhost:5000/web@sha256:dd"}
	for image, want := range map[string]string{
		"loja/web:1.9":                     "loja/web@sha256:aa",
		"docker.io/loja/web":               "loja/web@sha256:aa",
		"ghcr.io/loja/web:1.9@sha256:bb":   "ghcr.io/loja/web@sha256:bb",
		"docker.io/library/nginx:alpine":   "nginx@sha256:cc",
		"localhost:5000/web":               "localhost:5000/web@sha256:dd",
		"construida-aqui:local":            "",
		"registro.exemplo.com/loja/web:v1": "",
	} {
		if got := registryDigest(image, known); got != want {
			t.Errorf("%s: %q, esperado %q", image, got, want)
		}
	}
}
