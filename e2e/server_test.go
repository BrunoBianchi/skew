package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// O caminho inteiro: o comando envia, o servidor guarda, o gate responde e o servidor também executa.
func TestServer(t *testing.T) {
	t.Parallel()
	base := os.Getenv("RELEASELAB_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("defina RELEASELAB_TEST_DATABASE_URL para testar o servidor")
	}
	ctx := context.Background()
	db, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	for _, sql := range []string{"drop database if exists releaselab_e2e with (force)", "create database releaselab_e2e"} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	address, _ := url.Parse(base)
	address.Path = "/releaselab_e2e"

	dir := t.TempDir()
	program := filepath.Join(dir, "releaselab-api")
	if out, err := exec.Command("go", "build", "-o", program, "../cmd/releaselab-api").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(program, args...)
		cmd.Env = append(os.Environ(), "RELEASELAB_DATABASE_URL="+address.String())
		return cmd
	}
	newToken := func(role string) string {
		out, err := command("token", "create", "--org", "acme", "--name", role, "--role", role).Output()
		if err != nil {
			t.Fatal(err)
		}
		token, _, _ := strings.Cut(string(out), "\n")
		return token
	}
	token := newToken("write")

	free, _ := net.Listen("tcp", "127.0.0.1:0")
	listen := free.Addr().String()
	free.Close()
	server := "http://" + listen
	start := func() (stop func()) {
		config, _ := filepath.Abs("../examples/estoque/releaselab.yml")
		cmd := command("serve", "--listen", listen, "--data", filepath.Join(dir, "data"), "--project", "acme="+config)
		var log bytes.Buffer
		cmd.Stderr = &log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if res, err := http.Get(server + "/healthz"); err == nil && res.StatusCode == 200 {
				res.Body.Close()
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("o servidor não subiu:\n%s", log.String())
			}
		}
		return func() {
			cmd.Process.Signal(os.Interrupt)
			if err := cmd.Wait(); err != nil {
				t.Errorf("o servidor não encerrou bem: %v\n%s", err, log.String())
			}
		}
	}
	stop := start()

	get := func(method, path string, in, out any) {
		t.Helper()
		var body io.Reader
		if in != nil {
			raw, _ := json.Marshal(in)
			body = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, server+path, body)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 300 {
			t.Fatalf("%s %s: HTTP %d %s", method, path, res.StatusCode, raw)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	// O comando, como o CI o executaria: com o servidor configurado no ambiente.
	spec, _ := os.ReadFile("../examples/tests/pedido.spec.ts")
	app := repo(t, "v2", string(spec))
	// Só um commit identifica a candidata; uma pasta com mudanças pendentes não pode ser aprovada pelo gate.
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "2.4.0"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = app
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	releaselab := func(want int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = app
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "GITHUB_") && !strings.HasPrefix(kv, "GH_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "RELEASELAB_SERVER_URL="+server, "RELEASELAB_SERVER_TOKEN="+token)
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != want {
			t.Fatalf("releaselab %v: código %d, esperava %d\n%s", args, code, want, out)
		}
		return string(out)
	}

	sent := regexp.MustCompile(`enviado ao servidor: (\S+)`).FindStringSubmatch(releaselab(verdict.ExitFail, "run"))
	if sent == nil {
		t.Fatal("o resultado não foi enviado")
	}
	var detail api.ReleaseDetail
	get("GET", "/v1/releases/"+sent[1], nil, &detail)
	if detail.Verdict != verdict.TransitionRegression || detail.Note != "s: POST /api/orders → HTTP 400" || len(detail.Report.Files()) != 0 {
		t.Errorf("release: %+v", detail.Release)
	}
	if got := releaselab(verdict.ExitFail, "gate", "--candidate", detail.B.ID); !strings.Contains(got, "reprovada") {
		t.Errorf("gate: %s", got)
	}
	releaselab(verdict.ExitInconclusive, "gate", "--candidate", strings.Repeat("0", 40))
	if got := releaselab(0, "report", "--format", "junit"); !strings.HasPrefix(got, "<?xml") {
		t.Errorf("report: %s", got)
	}

	// Com o servidor fora do ar, o teste roda igual e o resultado espera na fila.
	stop()
	if got := releaselab(verdict.ExitFail, "run", "--profile", "quick"); !strings.Contains(got, "1 resultado(s) na fila") {
		t.Errorf("sem servidor:\n%s", got)
	}
	defer start()()
	if got := releaselab(0, "sync"); !strings.Contains(got, "1 enviado(s), 0 na fila") {
		t.Errorf("sync: %s", got)
	}

	// O servidor executa o projeto que o operador declarou, com o mesmo motor. Quem pede é o cliente de Python;
	// o de Node confere o resultado.
	client := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "PYTHONPATH=../sdk/python", "PYTHONDONTWRITEBYTECODE=1",
			"RELEASELAB_SERVER_URL="+server, "RELEASELAB_SERVER_TOKEN="+token)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	candidate := detail.B.ID
	id := client("python3", "testdata/cliente.py", candidate)
	get("GET", "/v1/releases/"+id, nil, &detail)
	if detail.Verdict != verdict.TransitionRegression || detail.Project != "estoque-web" {
		t.Errorf("release executada pelo servidor: %+v", detail.Release)
	}
	client("node", "testdata/cliente.js", candidate, id, newToken("admin"))
}
