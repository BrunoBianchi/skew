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
	r := &Report{Project: evil, Verdict: verdict.Fail, Versions: map[string]Version{"A": {Ref: evil}},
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
