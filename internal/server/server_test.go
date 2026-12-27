package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/upload"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

var ctx = context.Background()

// database cria um banco vazio só para este teste.
func database(t *testing.T) string {
	t.Helper()
	base := os.Getenv("RELEASELAB_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("defina RELEASELAB_TEST_DATABASE_URL para testar o servidor")
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := "releaselab_" + strings.ToLower(strings.NewReplacer("/", "_", "-", "_").Replace(t.Name()))
	for _, sql := range []string{"drop database if exists " + name + " with (force)", "create database " + name} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	return admin.Config().ConnString()[:strings.LastIndex(base, "/")] + "/" + name
}

type lab struct {
	*testing.T
	*Server
	url    string
	tokens map[string]string
}

// newLab sobe um servidor com duas organizações: acme e outra.
func newLab(t *testing.T, cfg Config) *lab {
	t.Helper()
	store, err := OpenStore(ctx, database(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	cfg.Data, cfg.Tool = cmp.Or(cfg.Data, t.TempDir()), "releaselab-api teste"
	s, err := New(ctx, store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(s.Handler())
	t.Cleanup(web.Close)
	l := &lab{t, s, web.URL, map[string]string{"": ""}}
	for _, x := range [][2]string{{"acme", "read"}, {"acme", "write"}, {"acme", "admin"}, {"outra", "admin"}} {
		if l.tokens[x[0]+" "+x[1]], err = store.CreateToken(ctx, x[0], x[1], Role(x[1])); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// call faz um pedido e confere o status.
func (l *lab) call(who, method, path string, body any, want int, out any) *http.Response {
	l.Helper()
	var in io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		in = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		in = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, l.url+path, in)
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+l.tokens[who])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		l.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		l.Fatalf("%s %s: HTTP %d, esperava %d\n%s", method, path, res.StatusCode, want, raw)
	}
	switch o := out.(type) {
	case nil:
	case *string:
		*o = string(raw)
	default:
		if err := json.Unmarshal(raw, out); err != nil {
			l.Fatalf("%s %s: %v\n%s", method, path, err, raw)
		}
	}
	return res
}

var began = time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)

// sample monta um relatório. Cada cenário recebe o resultado da transição A-B; os controles passam.
func sample(minute int, commit string, results map[string]verdict.Status) *report.Report {
	r := &report.Report{
		SchemaVersion: report.SchemaVersion, Tool: "releaselab teste", Project: "loja", StartedAt: began.Add(time.Duration(minute) * time.Minute), DurationMs: 1234,
		Context:  report.Context{Repository: "acme/loja", Branch: "main", Commit: commit, PullRequest: 7, RunURL: "https://github.com/acme/loja/actions/runs/1"},
		Versions: map[string]report.Version{"A": {Label: "v1", Source: "git", Ref: "v1", ID: sha("a")}, "B": {Label: "v2", Source: "git", Ref: "v2", ID: commit}},
	}
	for id, result := range results {
		s := report.Scenario{ID: id, Test: "tests/" + id + ".spec.ts", Critical: true}
		for _, tr := range verdict.Transitions {
			run := report.Run{Index: 1, Status: verdict.Pass, Timeline: []timeline.Event{}, Evidence: []report.Evidence{}}
			if tr == verdict.Transition {
				run.Status = result
			}
			s.Cells = append(s.Cells, report.Cell{Transition: tr, Runs: []report.Run{run}})
		}
		if result == verdict.Fail {
			s.Divergence = &report.Divergence{Run: 1, Event: timeline.Event{Kind: "request", Method: "POST", Path: "/pedidos", Status: 400}}
		}
		r.Scenarios = append(r.Scenarios, s)
	}
	r.Conclude()
	return r
}

func sha(c string) string { return strings.Repeat(c, 40) }

func (l *lab) send(r *report.Report) api.Release {
	l.Helper()
	var got api.Received
	l.call("acme write", "POST", "/v1/releases", r, 201, &got)
	return got.Release
}

func TestReleaseWithEvidence(t *testing.T) {
	l := newLab(t, Config{})
	rep := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Fail, "login": verdict.Pass})
	for i := range rep.Scenarios {
		if rep.Scenarios[i].ID == "compra" {
			rep.Scenarios[i].Cells[2].Runs[0].Evidence = []report.Evidence{
				{Name: "tela", Path: "evidence/compra/A-B-1/tela final.png", Kind: "image"},
				{Name: "página", Path: "evidence/compra/A-B-1/pagina.html", Kind: "file"},
			}
		}
	}
	dir := t.TempDir()
	if err := report.Write(dir, rep); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "evidence/compra/A-B-1")
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(folder, "tela final.png"), []byte("\x89PNG"), 0o644)
	os.WriteFile(filepath.Join(folder, "pagina.html"), []byte("<script>alert(1)</script>"), 0o644)

	client, err := upload.New(l.url, l.tokens["acme write"])
	if err != nil {
		t.Fatal(err)
	}
	first, err := client.Send(ctx, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := client.Send(ctx, dir, true); err != nil || again.ID != first.ID {
		t.Fatalf("o mesmo relatório virou outra release: %v %v", again, err)
	}
	if first.Verdict != verdict.TransitionRegression || first.Approved || first.ScenariosPassed != 1 || first.ScenariosTotal != 2 ||
		first.Note != "compra: POST /pedidos → HTTP 400" || first.B.ID != sha("b") || first.Context.PullRequest != 7 {
		t.Errorf("resumo: %+v", first)
	}

	path := "/v1/releases/" + first.ID
	var detail api.ReleaseDetail
	l.call("acme read", "GET", path, nil, 200, &detail)
	if detail.ID != first.ID || len(detail.Report.Scenarios) != 2 || detail.Report.Verdict != rep.Verdict {
		t.Errorf("detalhe: %+v", detail)
	}
	var list []api.Release
	l.call("acme read", "GET", "/v1/releases?project=loja&verdict=TRANSITION_REGRESSION&branch=main&pull=7", nil, 200, &list)
	if len(list) != 1 {
		t.Errorf("lista: %+v", list)
	}
	l.call("acme read", "GET", "/v1/releases?project=outro", nil, 200, &list)
	if list == nil || len(list) != 0 {
		t.Errorf("filtro por projeto: %+v", list)
	}

	// Uma página HTML enviada como evidência é baixada, nunca interpretada.
	var body string
	res := l.call("acme read", "GET", path+"/evidence/compra/A-B-1/pagina.html", nil, 200, &body)
	if res.Header.Get("Content-Type") != "application/octet-stream" || res.Header.Get("Content-Disposition") != "attachment" ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("cabeçalhos da evidência: %v", res.Header)
	}
	res = l.call("acme read", "GET", path+"/evidence/compra/A-B-1/tela%20final.png", nil, 200, &body)
	if res.Header.Get("Content-Type") != "image/png" || body != "\x89PNG" {
		t.Errorf("imagem: %v %q", res.Header, body)
	}
	res = l.call("", "GET", path+"/report.html", nil, 401, nil)
	if !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Basic ") {
		t.Error("o navegador não vai pedir o token")
	}
	req, _ := http.NewRequest("GET", l.url+path+"/report.html", nil)
	req.SetBasicAuth("qualquer", l.tokens["acme read"])
	if res, err = http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("relatório no navegador: %v %v", res, err)
	}

	// Outra organização não descobre nem que a release existe.
	for _, p := range []string{path, path + "/report.html", path + "/evidence/compra/A-B-1/pagina.html"} {
		l.call("outra admin", "GET", p, nil, 404, nil)
	}
	l.call("outra admin", "DELETE", path, nil, 404, nil)
	l.call("outra admin", "PUT", path+"/evidence/compra/A-B-1/pagina.html", []byte("x"), 404, nil)
	l.call("outra admin", "GET", "/v1/releases", nil, 200, &list)
	if len(list) != 0 {
		t.Errorf("vazou para outra organização: %+v", list)
	}

	l.call("acme write", "DELETE", path, nil, 403, nil)
	l.call("acme admin", "DELETE", path, nil, 204, nil)
	l.call("acme read", "GET", path, nil, 404, nil)
	if _, err := os.Stat(l.releaseDir(first.ID)); !os.IsNotExist(err) {
		t.Error("os arquivos ficaram no disco")
	}
}

func TestEvidenceIsLimitedToTheReport(t *testing.T) {
	l := newLab(t, Config{})
	rep := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Pass})
	rep.Scenarios[0].Cells[0].Runs[0].Evidence = []report.Evidence{{Path: "evidence/a.log", Kind: "log"}}
	id := l.send(rep).ID
	l.call("acme write", "PUT", "/v1/releases/"+id+"/evidence/b.log", []byte("x"), 404, nil)
	l.call("acme write", "PUT", "/v1/releases/"+id+"/evidence/..%2f..%2fb.log", []byte("x"), 404, nil)
	l.call("acme read", "GET", "/v1/releases/"+id+"/evidence/a.log", nil, 404, nil)
	l.call("acme read", "PUT", "/v1/releases/"+id+"/evidence/a.log", []byte("x"), 403, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			l.call("acme write", "PUT", "/v1/releases/"+id+"/evidence/a.log", []byte("primeiro"), 204, nil)
		})
	}
	wg.Wait()
	l.call("acme write", "PUT", "/v1/releases/"+id+"/evidence/a.log", []byte("trocado"), 204, nil)
	var body string
	l.call("acme read", "GET", "/v1/releases/"+id+"/evidence/a.log", nil, 200, &body)
	if body != "primeiro" {
		t.Errorf("a evidência foi substituída: %q", body)
	}
	if left, _ := filepath.Glob(filepath.Join(l.releaseDir(id), "evidence", ".envio-*")); len(left) != 0 {
		t.Errorf("arquivos temporários: %v", left)
	}
}

func TestRefusedReports(t *testing.T) {
	l := newLab(t, Config{})
	for name, change := range map[string]func(*report.Report){
		"aprovação forjada": func(r *report.Report) { r.Approved, r.Verdict = true, verdict.Pass },
		"no futuro":         func(r *report.Report) { r.StartedAt = time.Now().Add(48 * time.Hour) },
		"evidência fora": func(r *report.Report) {
			r.Scenarios[0].Cells[0].Runs[0].Evidence = []report.Evidence{{Path: "evidence/../../x"}}
		},
		"cenário com caractere": func(r *report.Report) { r.Scenarios[0].ID = "a\x00" },
		"sem cenários":          func(r *report.Report) { r.Scenarios = nil },
	} {
		rep := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Fail})
		change(rep)
		t.Log(name)
		l.call("acme write", "POST", "/v1/releases", rep, 422, nil)
	}
	l.call("acme write", "POST", "/v1/releases", []byte("{"), 422, nil)
	l.call("acme read", "POST", "/v1/releases", []byte("{}"), 403, nil)
	l.call("", "GET", "/v1/overview", nil, 401, nil)
	// O PostgreSQL não aceita o caractere nulo; o relatório aceita, porque uma página pode produzi-lo.
	rep := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Inconclusive})
	rep.Scenarios[0].Cells[2].Runs[0].Error = "console: \x00"
	rep.Context.Branch = "a\x00b"
	if got := l.send(rep); got.Context.Branch != "ab" {
		t.Errorf("branch: %q", got.Context.Branch)
	}
}

func TestRevokedToken(t *testing.T) {
	l := newLab(t, Config{})
	list, err := l.store.Tokens(ctx)
	if err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	l.call("acme read", "GET", "/v1/overview", nil, 200, nil)
	for _, x := range list {
		if x.Org == "acme" && x.Role == Read {
			if err := l.store.RevokeToken(ctx, x.ID); err != nil {
				t.Fatal(err)
			}
			if l.store.RevokeToken(ctx, x.ID) == nil {
				t.Error("revogou duas vezes")
			}
		}
	}
	l.call("acme read", "GET", "/v1/overview", nil, 401, nil)
	if _, err := l.store.CreateToken(ctx, "acme", "x", "dono"); err == nil {
		t.Error("aceitou um papel que não existe")
	}
}

func TestGate(t *testing.T) {
	l := newLab(t, Config{})
	client, _ := upload.New(l.url, l.tokens["acme read"])
	ask := func(candidate, baseline string) *api.Gate {
		t.Helper()
		g, err := client.Gate(ctx, "loja", candidate, baseline)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if _, err := client.Gate(ctx, "loja", sha("b"), ""); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("sem teste não há resposta: %v", err)
	}

	partial := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Pass})
	partial.Partial = true
	l.send(partial)
	if _, err := client.Gate(ctx, "loja", sha("b"), ""); err == nil {
		t.Error("uma execução parcial liberou a publicação")
	}

	l.send(sample(1, sha("b"), map[string]verdict.Status{"compra": verdict.Pass}))
	if g := ask(sha("b"), sha("a")); !g.Approved || g.Baseline != sha("a") {
		t.Errorf("aprovada: %+v", g)
	}
	if _, err := client.Gate(ctx, "loja", sha("b"), sha("c")); err == nil {
		t.Error("aprovou contra uma versão em uso que não foi testada")
	}
	l.send(sample(3, sha("b"), map[string]verdict.Status{"compra": verdict.Fail}))
	l.send(sample(2, sha("b"), map[string]verdict.Status{"compra": verdict.Pass})) // chegou depois, mas é mais antigo
	if g := ask(sha("b"), ""); g.Approved || g.Verdict != verdict.TransitionRegression || !strings.Contains(g.Reason, "HTTP 400") {
		t.Errorf("reprovada: %+v", g)
	}
	l.call("acme read", "GET", "/v1/projects/loja/gates/"+sha("b"), nil, 409, nil)
	l.send(sample(4, sha("b"), map[string]verdict.Status{"compra": verdict.Inconclusive}))
	if g := ask(sha("b"), ""); g.Approved || !strings.HasPrefix(g.Reason, "inconclusiva") {
		t.Errorf("inconclusiva: %+v", g)
	}
	l.call("outra admin", "GET", "/v1/projects/loja/gates/"+sha("b"), nil, 404, nil)

	// Uma imagem é procurada pelo digest.
	image := sample(5, "", map[string]verdict.Status{"compra": verdict.Pass})
	digest := "sha256:" + strings.Repeat("d", 64)
	image.Versions["B"] = report.Version{Source: "image", Ref: "loja:2", Label: "loja:2", ID: digest}
	l.send(image)
	if g := ask(digest, ""); !g.Approved {
		t.Errorf("imagem: %+v", g)
	}
}

func TestOverview(t *testing.T) {
	l := newLab(t, Config{})
	l.send(sample(0, sha("1"), map[string]verdict.Status{"compra": verdict.Fail, "login": verdict.Fail}))
	l.send(sample(1, sha("2"), map[string]verdict.Status{"compra": verdict.Pass, "login": verdict.Inconclusive}))
	l.send(sample(2, sha("3"), map[string]verdict.Status{"compra": verdict.Fail, "login": verdict.Inconclusive, "conta": verdict.Pass}))
	last := l.send(sample(3, sha("4"), map[string]verdict.Status{"compra": verdict.Fail}))
	other := sample(4, sha("5"), map[string]verdict.Status{"compra": verdict.Pass})
	other.Context.Branch, other.Versions["A"] = "outra", report.Version{Label: "v2", ID: sha("4")}
	l.send(other)
	fixed := sample(4, sha("6"), map[string]verdict.Status{"agenda": verdict.Fail})
	fixed.Project = "clinica"
	l.send(fixed)
	fixed = sample(5, sha("6"), map[string]verdict.Status{"agenda": verdict.Pass})
	fixed.Project = "clinica"
	l.send(fixed)

	var o api.Overview
	l.call("acme read", "GET", "/v1/overview", nil, 200, &o)
	if o.Days != 30 || o.Releases != 7 || o.Projects != 2 || o.ScenariosPassed != 4 || o.ScenariosTotal != 11 || o.RegressionsFixed != 1 {
		t.Errorf("visão geral: %+v", o)
	}
	open := map[string]api.Regression{}
	for _, r := range o.RegressionsOpen {
		open[r.Scenario] = r
	}
	// compra foi corrigida e quebrou de novo; login segue aberta porque inconclusivo não prova nada.
	if len(open) != 2 || !open["compra"].Since.Equal(began.Add(2*time.Minute)) || open["compra"].ReleaseID != last.ID || !open["login"].Since.Equal(began) {
		t.Errorf("abertas: %+v", o.RegressionsOpen)
	}
	l.call("acme read", "GET", "/v1/overview?project=clinica&days=7", nil, 200, &o)
	if o.Days != 7 || o.Releases != 2 || o.RegressionsOpen == nil || len(o.RegressionsOpen) != 0 {
		t.Errorf("filtro: %+v", o)
	}
	l.call("acme read", "GET", "/v1/overview?days=0", nil, 400, nil)

	var projects []api.Project
	l.call("acme read", "GET", "/v1/projects", nil, 200, &projects)
	if len(projects) != 2 || projects[0].Name != "clinica" || projects[1].Latest.Context.Branch != "outra" || len(projects[1].OnAir) != 2 || projects[1].OnAir[1].Label != "v2" {
		t.Errorf("projetos: %+v", projects)
	}
}

func TestRetention(t *testing.T) {
	l := newLab(t, Config{Retention: 24 * time.Hour})
	old, recent := l.send(sample(0, sha("1"), map[string]verdict.Status{"a": verdict.Pass})), l.send(sample(1, sha("2"), map[string]verdict.Status{"a": verdict.Pass}))
	for _, id := range []string{old.ID, recent.ID} {
		os.MkdirAll(l.releaseDir(id), 0o700)
	}
	keep := filepath.Join(l.Data, "releases", "anotações")
	os.MkdirAll(keep, 0o700)
	if _, err := l.store.db.Exec(ctx, `update releases set received_at = now() - interval '2 days' where id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	l.call("acme read", "GET", "/v1/releases/"+old.ID, nil, 404, nil)
	l.call("acme read", "GET", "/v1/releases/"+recent.ID, nil, 200, nil)
	for path, exists := range map[string]bool{l.releaseDir(old.ID): false, l.releaseDir(recent.ID): true, keep: true} {
		if _, err := os.Stat(path); (err == nil) != exists {
			t.Errorf("%s: existe=%t", path, err == nil)
		}
	}
}

func TestMigrationsRunOnce(t *testing.T) {
	url := database(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			s, err := OpenStore(ctx, url)
			if err != nil {
				t.Error(err)
				return
			}
			s.Close()
		})
	}
	wg.Wait()
	if _, err := OpenStore(ctx, "postgres://ana:senha@%zz/x"); err == nil || strings.Contains(err.Error(), "senha@") {
		t.Errorf("a senha não pode aparecer no erro: %v", err)
	}
}
