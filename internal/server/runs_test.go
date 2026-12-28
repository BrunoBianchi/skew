package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// project cria um projeto cuja aplicação encerra ao subir: a execução termina rápido, sem conseguir testar.
// O interpretador de mentira dispensa o Playwright, que não chega a ser usado.
func project(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "releaselab.yml"), []byte(`project: loja
versions:
  A: {git: main, start: "true"}
  B: {path: ., start: "true"}
playwright: {python: "true"}
scenarios:
  - {id: compra, test: compra_test.py}
`), 0o644)
	os.WriteFile(filepath.Join(dir, "compra_test.py"), nil, 0o644)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	return filepath.Join(dir, "releaselab.yml")
}

func TestRunQueue(t *testing.T) {
	file := project(t)
	l := newLab(t, Config{Projects: []Project{{"acme", file}}})
	for _, x := range []struct {
		who  string
		in   api.RunRequest
		want int
	}{
		{"acme read", api.RunRequest{Project: "loja"}, 403},
		{"outra admin", api.RunRequest{Project: "loja"}, 404},
		{"acme write", api.RunRequest{Project: "outro"}, 404},
		{"acme write", api.RunRequest{Project: "loja", A: "--upload-pack=x"}, 422},
		{"acme write", api.RunRequest{Project: "loja", B: "main:main"}, 422},
		{"acme write", api.RunRequest{Project: "loja", B: "a..b"}, 422},
		{"acme write", api.RunRequest{Project: "loja", B: "pull/7/head"}, 422},
		{"acme write", api.RunRequest{Project: "loja", Scenario: "não existe"}, 422},
	} {
		var e string
		l.call(x.who, "POST", "/v1/runs", x.in, x.want, &e)
		if strings.Contains(e, filepath.Dir(file)) {
			t.Errorf("a resposta mostra um caminho do servidor: %s", e)
		}
	}
	l.call("acme write", "POST", "/v1/runs", map[string]string{"project": "loja", "command": "rm -rf /"}, 400, nil)

	var projects []api.Project
	l.call("acme read", "GET", "/v1/projects", nil, 200, &projects)
	if len(projects) != 1 || !projects[0].Runnable {
		t.Errorf("projetos: %+v", projects)
	}
	l.call("outra admin", "GET", "/v1/projects", nil, 200, &projects)
	if len(projects) != 0 {
		t.Errorf("outra organização vê o projeto: %+v", projects)
	}

	var first, second, third api.Run
	l.call("acme write", "POST", "/v1/runs", api.RunRequest{Project: "loja"}, 202, &first)
	l.call("acme write", "POST", "/v1/runs", api.RunRequest{Project: "loja", A: "deployed:prod"}, 202, &second)
	l.call("outra admin", "GET", "/v1/runs/"+first.ID, nil, 404, nil)
	l.call("outra admin", "POST", "/v1/runs/"+second.ID+"/cancel", nil, 404, nil)
	l.call("acme write", "POST", "/v1/runs/"+second.ID+"/cancel", nil, 202, &second)
	if second.Status != api.RunCanceled || second.FinishedAt == nil {
		t.Errorf("cancelar na fila: %+v", second)
	}
	l.call("acme write", "POST", "/v1/runs", api.RunRequest{Project: "loja", B: "nao-existe"}, 202, &third)
	for range 2 {
		if more, err := l.runNext(ctx); !more || err != nil {
			t.Fatal(more, err)
		}
	}
	if more, _ := l.runNext(ctx); more {
		t.Error("executou o que foi cancelado")
	}

	// A aplicação não subiu: há um relatório, e ele é inconclusivo. O log do servidor fica fora dele.
	l.call("acme read", "GET", "/v1/runs/"+first.ID, nil, 200, &first)
	if first.Status != api.RunDone || first.ReleaseID == "" {
		t.Fatalf("execução: %+v", first)
	}
	var release api.ReleaseDetail
	l.call("acme read", "GET", "/v1/releases/"+first.ReleaseID, nil, 200, &release)
	if release.Verdict != verdict.Inconclusive || release.Approved || len(release.Report.Files()) != 0 {
		t.Errorf("release: %+v", release.Release)
	}
	if _, err := os.Stat(filepath.Join(l.runDir(first.ID), "report")); !os.IsNotExist(err) {
		t.Error("a pasta de trabalho ficou no disco")
	}

	// A versão não existe: não há o que testar, e a execução falha com o motivo.
	l.call("acme read", "GET", "/v1/runs/"+third.ID, nil, 200, &third)
	if third.Status != api.RunFailed || !strings.Contains(third.Error, "nao-existe") || third.ReleaseID != "" {
		t.Errorf("execução: %+v", third)
	}
	var log string
	l.call("acme read", "GET", "/v1/runs/"+third.ID+"/log", nil, 200, &log)
	if !strings.Contains(log, "erro:") {
		t.Errorf("log: %q", log)
	}
	var runs []api.Run
	l.call("acme read", "GET", "/v1/runs?project=loja", nil, 200, &runs)
	if len(runs) != 3 {
		t.Errorf("lista: %+v", runs)
	}
}

func TestAbandonedRunIsReported(t *testing.T) {
	l := newLab(t, Config{Projects: []Project{{"acme", project(t)}}})
	var run api.Run
	l.call("acme write", "POST", "/v1/runs", api.RunRequest{Project: "loja"}, 202, &run)
	if _, err := l.store.db.Exec(ctx, `update runs set status = 'running', heartbeat_at = now() - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.abandoned(ctx); err != nil {
		t.Fatal(err)
	}
	l.call("acme read", "GET", "/v1/runs/"+run.ID, nil, 200, &run)
	if run.Status != api.RunFailed || !strings.Contains(run.Error, "parou") {
		t.Errorf("%+v", run)
	}
}

// Uma execução pode acabar sem relatório de várias formas, e nenhuma delas pode deixar o check em andamento para sempre.
func TestRunWithoutResultClosesTheCheck(t *testing.T) {
	l, g := newGitHubLab(t, Config{Projects: []Project{{"acme", project(t)}}})
	rerun := func(commit string) string {
		t.Helper()
		l.send(sample(0, commit, map[string]verdict.Status{"compra": verdict.Fail}))
		l.sync()
		id, _, _, _, _ := g.check(commit)
		l.hook("check_run", rerequest(commit, id))
		l.sync()
		if _, status, _, _, _ := g.check(commit); status != "queued" {
			t.Fatalf("na fila, o check está como %q", status)
		}
		var runs []api.Run
		l.call("acme read", "GET", "/v1/runs", nil, 200, &runs)
		return runs[0].ID
	}
	// O processo morreu um minuto depois de começar, sem encerrar nada; outro sobe e arruma.
	crash := func(run string, before func()) {
		t.Helper()
		if _, err := l.store.db.Exec(ctx, `update runs set status = 'running', started_at = $2, heartbeat_at = now() - interval '2 minutes' where id = $1`,
			run, began.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		before()
		if _, err := l.abandoned(ctx); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(commit, conclusion, title string) {
		t.Helper()
		l.sync()
		if _, status, got, about, _ := g.check(commit); status != "completed" || got != conclusion || about != title {
			t.Errorf("%s %s %q", status, got, about)
		}
	}

	l.call("acme write", "POST", "/v1/runs/"+rerun(sha("b"))+"/cancel", nil, 202, nil)
	expect(sha("b"), "failure", "Não foi possível testar")

	crash(rerun(sha("c")), func() {})
	expect(sha("c"), "failure", "Não foi possível testar")

	// O workflow testou o mesmo commit depois que a execução daqui começou: vale o resultado dele.
	crash(rerun(sha("d")), func() { l.send(sample(2, sha("d"), map[string]verdict.Status{"compra": verdict.Pass})) })
	expect(sha("d"), "success", "As jornadas sobrevivem ao deploy")
}

func TestRerunOnTheServer(t *testing.T) {
	l, g := newGitHubLab(t, Config{Projects: []Project{{"acme", project(t)}}})
	l.send(sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Fail}))
	l.sync()
	id, _, _, _, _ := g.check(sha("b"))
	l.hook("check_run", rerequest(sha("b"), id))
	var runs []api.Run
	l.call("acme read", "GET", "/v1/runs", nil, 200, &runs)
	if len(runs) != 1 || runs[0].B != sha("b") || runs[0].Status != api.RunQueued {
		t.Fatalf("fila: %+v", runs)
	}
	if _, err := l.runNext(ctx); err != nil {
		t.Fatal(err)
	}
	l.sync()
	// A execução não chegou a testar: o check fecha como falha, e não fica pendente para sempre.
	if _, status, conclusion, title, _ := g.check(sha("b")); status != "completed" || conclusion != "failure" || title != "Não foi possível testar" {
		t.Errorf("%s %s %q", status, conclusion, title)
	}
}

func TestWorkStopsWithTheContext(t *testing.T) {
	l := newLab(t, Config{Projects: []Project{{"acme", project(t)}}})
	done := make(chan struct{})
	work, cancel := context.WithCancel(ctx)
	go func() { l.Work(work); close(done) }()
	var run api.Run
	l.call("acme write", "POST", "/v1/runs", api.RunRequest{Project: "loja"}, 202, &run)
	for deadline := time.Now().Add(20 * time.Second); run.FinishedAt == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		l.call("acme read", "GET", "/v1/runs/"+run.ID, nil, 200, &run)
	}
	if run.FinishedAt == nil {
		t.Error("a fila não andou")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("o trabalho em segundo plano não parou")
	}
}
