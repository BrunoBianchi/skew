package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

const configuration = `project: loja
app: {start: "true", port: 3000}
versions: {A: {git: main}}
scenarios:
  - {id: pedido, test: tests/pedido.spec.ts}
  - {id: perfil, test: tests/perfil.spec.ts, critical: false}
`

func newProject(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "releaselab.yml")
	if err := os.WriteFile(file, []byte(configuration), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// connect sobe o servidor em memória e devolve uma função que chama uma ferramenta.
func connect(t *testing.T, o Options) (call func(tool string, args map[string]any, out any) string, session *mcp.ClientSession) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	a, b := mcp.NewInMemoryTransports()
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, a, o) }()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "teste"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		session.Close()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
		cancel()
	})
	return func(tool string, args map[string]any, out any) string {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			return err.Error()
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			return text
		}
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s devolveu %s", tool, text)
		}
		return ""
	}, session
}

func request(version, body string, status int, after bool) timeline.Event {
	return timeline.Event{Kind: timeline.KindRequest, Version: version, Method: "POST", Path: "/api/orders", Status: status, RequestBody: body, AfterSwitch: after}
}

// broken grava um relatório em que a troca falhou.
func broken(t *testing.T, file string) *report.Report {
	t.Helper()
	bad := request("B", `{"quantidade":2}`, 400, true)
	r := &report.Report{SchemaVersion: report.SchemaVersion, Project: "loja", StartedAt: time.Now(), Verdict: verdict.TransitionRegression,
		Versions: map[string]report.Version{"A": {Label: "main", ID: "aaaa"}, "B": {Label: "local"}},
		Scenarios: []report.Scenario{
			{ID: "perfil", Test: "tests/perfil.spec.ts", Cells: []report.Cell{{Transition: "A-B", Runs: []report.Run{{Index: 1, Status: verdict.Pass}}}}},
			{ID: "pedido", Critical: true, Test: "tests/pedido.spec.ts", Verdict: verdict.TransitionRegression, Reason: "quebra no meio",
				Divergence: &report.Divergence{Run: 1, Event: bad}, Reproduce: "releaselab run --scenario pedido --a aaaa",
				Cells: []report.Cell{
					{Transition: "A-A", Status: verdict.Pass, Runs: []report.Run{{Index: 1, Status: verdict.Pass, Timeline: []timeline.Event{request("A", `{"quantidade":2}`, 201, true)}}}},
					{Transition: "B-B", Status: verdict.Pass, Runs: []report.Run{{Index: 1, Status: verdict.Pass}}},
					{Transition: "A-B", Status: verdict.Fail, Runs: []report.Run{{Index: 1, Status: verdict.Fail, Error: "sumiu o pedido",
						Timeline: []timeline.Event{{Kind: timeline.KindSwitch, Message: "troca de A para B"}, bad},
						Evidence: []report.Evidence{{Name: "server-B.log", Path: "evidence/pedido/server-B.log", Kind: "log"}, {Name: "Fim da jornada", Path: "evidence/pedido/fim.png", Kind: "image"}}}}},
				}},
		}}
	r.Conclude()
	dir := reportDir(file)
	if err := os.MkdirAll(filepath.Join(dir, "evidence", "pedido"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "evidence", "pedido", "server-B.log"), []byte(strings.Repeat("ruído\n", 2000)+"ERROR quantity é obrigatório\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := report.Write(dir, r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTools(t *testing.T) {
	file := newProject(t)
	call, session := connect(t, Options{Files: []string{file}, Version: "1", Patience: time.Second,
		Execute: func(_ context.Context, cfg *config.Config, _ io.Writer) (*report.Report, string, error) {
			return broken(t, file), reportDir(file), nil
		}})

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range tools.Tools {
		names = append(names, fmt.Sprintf("%s:%v", x.Name, x.Annotations.ReadOnlyHint))
	}
	want := "get_failure_evidence:true get_reproduction_command:true get_run_result:true list_scenarios:true run_transition_test:false validate_config:true"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("ferramentas: %s", got)
	}

	var listed listing
	call("list_scenarios", nil, &listed)
	if p := listed.Projects[0]; p.Project != "loja" || p.A != "git: main" || p.B != "pasta: ." || len(p.Scenarios) != 2 || p.Scenarios[1].Critical || strings.Join(p.Profiles, " ") != "quick release" {
		t.Errorf("list_scenarios: %+v", p)
	}
	var r result
	if e := call("get_run_result", nil, &r); !strings.Contains(e, "não há relatório") {
		t.Errorf("sem nenhum teste: %q", e)
	}
	call("run_transition_test", nil, &r)
	if r.Status != "done" || r.Approved || r.Verdict != verdict.TransitionRegression || r.Scenarios[1].Divergence != "POST /api/orders → HTTP 400" || r.Scenarios[1].Error != "sumiu o pedido" || r.Versions["A"] != "main aaaa" {
		t.Errorf("run_transition_test: %+v", r)
	}

	var ev evidence
	call("get_failure_evidence", nil, &ev)
	if ev.Scenario != "pedido" || ev.Transition != "A-B" || ev.Divergence != `[B] POST /api/orders → HTTP 400 | enviado: {"quantidade":2}` {
		t.Errorf("evidência: %+v", ev)
	}
	if got := strings.Join(ev.Controls, "; "); got != `A-A: [A] POST /api/orders → HTTP 201 | enviado: {"quantidade":2}; B-B: não acontece` {
		t.Errorf("controles: %s", got)
	}
	if len(ev.Logs) != 1 || !strings.HasSuffix(ev.Logs[0].Tail, "ERROR quantity é obrigatório") || !strings.HasPrefix(ev.Logs[0].Tail, "ruído\n") || len(ev.Logs[0].Tail) > maxTail {
		t.Errorf("registros: %.200v", ev.Logs)
	}
	if len(ev.Files) != 1 || !filepath.IsAbs(ev.Files[0].Path) {
		t.Errorf("arquivos: %+v", ev.Files)
	}

	var rep reproduction
	if call("get_reproduction_command", map[string]any{"scenario": "pedido"}, &rep); rep.Command != "releaselab run --scenario pedido --a aaaa" {
		t.Errorf("reprodução: %+v", rep)
	}
	if e := call("get_reproduction_command", map[string]any{"scenario": "outro"}, &rep); !strings.Contains(e, `não executou o cenário "outro"`) {
		t.Errorf("cenário inexistente: %q", e)
	}
}

// Um agente só alcança o que a pessoa ofereceu ao subir o servidor.
func TestRefuses(t *testing.T) {
	a, b := newProject(t), newProject(t)
	ran := 0
	call, _ := connect(t, Options{Files: []string{a, b}, Patience: time.Second,
		Execute: func(_ context.Context, cfg *config.Config, _ io.Writer) (*report.Report, string, error) {
			ran++
			return broken(t, cfg.File), "", nil
		}})
	var out map[string]any
	for name, args := range map[string]map[string]any{
		"dois projetos, nenhum escolhido": {},
		"configuração de fora":            {"config": filepath.Join(t.TempDir(), "outra.yml")},
		"commit":                          {"config": a, "b": "9b737f0c2f0d3e4a5b6c7d8e9f0a1b2c3d4e5f60"},
		"commit curto":                    {"config": a, "b": "9b737f0"},
		"pull request":                    {"config": a, "a": "pull/7/head"},
		"ref completa":                    {"config": a, "a": "refs/pull/7/head"},
		"opção do git":                    {"config": a, "a": "--upload-pack=x"},
		"imagem":                          {"config": a, "imageB": "outra/imagem"},
		"cenário inexistente":             {"config": a, "scenario": "outro"},
	} {
		if e := call("run_transition_test", args, &out); e == "" {
			t.Errorf("%s: aceito", name)
		}
	}
	if ran != 0 {
		t.Errorf("%d teste(s) rodaram", ran)
	}
	if e := call("run_transition_test", map[string]any{"config": b, "a": "release/2.0", "b": "feature-x"}, &out); e != "" || ran != 1 {
		t.Errorf("branches: %q, %d teste(s)", e, ran)
	}
}

func TestLongRun(t *testing.T) {
	file := newProject(t)
	release, stopped := make(chan error), make(chan struct{})
	call, session := connect(t, Options{Files: []string{file}, Patience: 20 * time.Millisecond,
		Execute: func(ctx context.Context, _ *config.Config, log io.Writer) (*report.Report, string, error) {
			fmt.Fprintln(log, "Preparando A (main) token=segredo")
			select {
			case err := <-release:
				return nil, "", err
			case <-ctx.Done():
				close(stopped)
				return nil, "", ctx.Err()
			}
		}})
	var r result
	call("run_transition_test", nil, &r)
	if r.Status != "running" || r.Approved || !strings.Contains(r.Message, "Preparando A (main) token=[REMOVIDO]") {
		t.Errorf("em andamento: %+v", r)
	}
	if e := call("run_transition_test", nil, &r); !strings.Contains(e, "já há um teste em andamento") {
		t.Errorf("segundo teste: %q", e)
	}
	release <- errors.New("a porta está ocupada")
	r = result{}
	call("get_run_result", nil, &r)
	if r.Status != "failed" || r.Approved || !strings.Contains(r.Message, "a porta está ocupada") {
		t.Errorf("sem conseguir testar: %+v", r)
	}
	// Se o cliente sai no meio de um teste, o servidor o interrompe e espera a limpeza.
	call("run_transition_test", nil, &r)
	session.Close()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("o teste continuou depois que o cliente saiu")
	}
}

func TestLongTimeline(t *testing.T) {
	var events []timeline.Event
	for i := range 200 {
		if i == 100 {
			events = append(events, timeline.Event{Kind: timeline.KindSwitch, Message: "troca"})
		}
		events = append(events, timeline.Event{Kind: timeline.KindRequest, Method: "GET", Path: fmt.Sprint("/", i), Version: "A"})
	}
	out := lines(events)
	if len(out) != maxEvents+2 || !strings.Contains(out[0], "201 eventos") || !strings.Contains(strings.Join(out, "\n"), "troca") {
		t.Errorf("%d linhas: %s … %s", len(out), out[0], out[len(out)-1])
	}
}
