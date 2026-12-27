package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

func TestPrepareNeverDeletesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "tese.docx")
	os.WriteFile(keep, nil, 0o644)
	os.WriteFile(filepath.Join(dir, "report.json"), nil, 0o644)
	if err := Prepare(dir); err == nil {
		t.Error("aceitou uma pasta com arquivos de outra pessoa")
	}
	if _, err := os.Stat(filepath.Join(dir, "report.json")); err != nil {
		t.Error("apagou algo antes de recusar a pasta")
	}
	os.Remove(keep)
	if err := Prepare(dir); err != nil {
		t.Error(err)
	}
}

func TestUntrustedContentIsEscaped(t *testing.T) {
	evil := "<script>alert(1)</script>\n```\n@time"
	r := &Report{Project: evil, Verdict: verdict.Fail, Versions: map[string]Version{"A": {Label: evil}},
		Scenarios: []Scenario{{ID: "s", Verdict: verdict.Fail, Cells: []Cell{{Transition: "A-B", Status: verdict.Fail,
			Runs: []Run{{Status: verdict.Fail, Error: evil, Timeline: []timeline.Event{{Kind: "console", Message: evil}}}}}}}}}
	html, err := HTML(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "<script>") {
		t.Error("HTML não escapado")
	}
	md := Markdown(r)
	if !strings.Contains(md, "````text\n"+evil+"\n````") {
		t.Errorf("a cerca do bloco pode ser fechada pelo conteúdo:\n%s", md)
	}
	if before, _, _ := strings.Cut(md, "<details>"); strings.Contains(before, "<script>") || strings.Contains(before, "@time") {
		t.Errorf("Markdown não escapado:\n%s", before)
	}
	if _, err := JUnit(r); err != nil {
		t.Error(err)
	}
}

func run(s verdict.Status) []Run { return []Run{{Index: 1, Status: s}} }

func broken(critical bool) Scenario {
	return Scenario{ID: "compra", Critical: critical, Verdict: verdict.Pass, Cells: []Cell{
		{Transition: "A-A", Runs: run(verdict.Pass)}, {Transition: "B-B", Runs: run(verdict.Pass)}, {Transition: "A-B", Runs: run(verdict.Fail)},
	}, Divergence: &Divergence{Run: 1, Event: timeline.Event{Kind: "request", Method: "POST", Path: "/pedidos", Status: 400, ResponseBody: `{"erro":"interno"}`}}}
}

func TestConclude(t *testing.T) {
	r := &Report{Verdict: verdict.Pass, Approved: true, Scenarios: []Scenario{broken(true)}}
	if code := r.Conclude(); code != verdict.ExitFail || r.Approved || r.Verdict != verdict.TransitionRegression {
		t.Errorf("os vereditos gravados não podem valer mais que as execuções: %d, %+v", code, r)
	}
	ok := Scenario{ID: "login", Critical: true, Cells: []Cell{{Transition: "A-B", Runs: run(verdict.Pass)}}}
	r.Scenarios = []Scenario{broken(false), ok}
	if code := r.Conclude(); code != verdict.ExitPass || !r.Approved || r.Verdict != verdict.TransitionRegression {
		t.Errorf("cenário não crítico: %d, %+v", code, r)
	}
}

func TestSummaryHasNoPayload(t *testing.T) {
	r := &Report{Scenarios: []Scenario{broken(true)}}
	r.Conclude()
	md := Markdown(r)
	if strings.Contains(md, "interno") || !strings.Contains(md, "POST /pedidos → HTTP 400") {
		t.Errorf("o resumo deve citar a requisição sem os corpos:\n%s", md)
	}
	if html, _ := HTML(r); !strings.Contains(string(html), "interno") {
		t.Error("o relatório deve ter o corpo da resposta")
	}
}
