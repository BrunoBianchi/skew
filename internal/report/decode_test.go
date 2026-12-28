package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/verdict"
)

func valid() *Report {
	r := &Report{SchemaVersion: SchemaVersion, Project: "loja", StartedAt: time.Now(), Versions: map[string]Version{"A": {}, "B": {}},
		Scenarios: []Scenario{broken(true)}}
	r.Scenarios[0].Cells[2].Runs[0].Evidence = []Evidence{{Name: "tela", Path: "evidence/compra/A-B-1/tela.png", Kind: "image"}}
	r.Conclude()
	return r
}

func TestDecode(t *testing.T) {
	raw, _ := json.Marshal(valid())
	r, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict != verdict.TransitionRegression || len(r.Files()) != 1 || r.Passed() != 0 || r.Note() != "compra: POST /pedidos → HTTP 400" {
		t.Errorf("relatório: %+v", r)
	}
	if clean := r.WithoutEvidence(); len(clean.Files()) != 0 || len(r.Files()) != 1 {
		t.Error("WithoutEvidence precisa devolver uma cópia limpa e não mexer no original")
	}
}

// Quem envia o relatório é a máquina que rodou o código em teste: nada que ele afirma vale sem conferência.
func TestDecodeRefuses(t *testing.T) {
	path := func(p string) func(*Report) {
		return func(r *Report) { r.Scenarios[0].Cells[2].Runs[0].Evidence[0].Path = p }
	}
	for name, change := range map[string]func(*Report){
		"aprovação forjada":   func(r *Report) { r.Approved = true },
		"veredito forjado":    func(r *Report) { r.Verdict = verdict.Pass },
		"esquema futuro":      func(r *Report) { r.SchemaVersion++ },
		"sem projeto":         func(r *Report) { r.Project = "" },
		"sem versões":         func(r *Report) { r.Versions = nil },
		"versão C":            func(r *Report) { r.Versions["C"] = Version{} },
		"cenário repetido":    func(r *Report) { r.Scenarios = append(r.Scenarios, r.Scenarios[0]) },
		"transição inventada": func(r *Report) { r.Scenarios[0].Cells[0].Transition = "B-A" },
		"transição repetida":  func(r *Report) { r.Scenarios[0].Cells[0].Transition = "A-B" },
		"estado inventado":    func(r *Report) { r.Scenarios[0].Cells[0].Runs[0].Status = "OK" },
		"fora da pasta":       path("evidence/../../../etc/passwd"),
		"caminho absoluto":    path("/etc/passwd"),
		"outra pasta":         path("report.json"),
		"não normalizado":     path("evidence//a"),
		"barra invertida":     path(`evidence/..\a`),
	} {
		r := valid()
		change(r)
		raw, _ := json.Marshal(r)
		if _, err := Decode(raw); err == nil {
			t.Errorf("%s: aceito", name)
		}
	}
}

func TestPartialIsVisible(t *testing.T) {
	r := valid()
	r.Partial = true
	html, err := HTML(r)
	if err != nil {
		t.Fatal(err)
	}
	for format, text := range map[string]string{"HTML": string(html), "Markdown": Markdown(r)} {
		if !strings.Contains(strings.ToLower(text), "execução parcial") {
			t.Errorf("%s não avisa que a execução foi parcial", format)
		}
	}
}

func TestFailure(t *testing.T) {
	cell := func(transition string, runs ...verdict.Status) Cell {
		c := Cell{Transition: transition}
		for i, s := range runs {
			c.Runs = append(c.Runs, Run{Index: i + 1, Status: s})
		}
		return c
	}
	for want, s := range map[string]Scenario{
		"/0":    {Cells: []Cell{cell("A-A", "PASS"), cell("B-B", "PASS"), cell("A-B", "PASS")}},
		"A-B/1": {Cells: []Cell{cell("A-A", "PASS"), cell("B-B", "PASS"), cell("A-B", "FAIL", "FAIL")}},
		"A-B/2": {Cells: []Cell{cell("A-A", "PASS"), cell("A-B", "FAIL", "FAIL")}, Divergence: &Divergence{Run: 2}},
		"B-B/2": {Cells: []Cell{cell("A-A", "PASS"), cell("B-B", "PASS", "FAIL"), cell("A-B", "FAIL")}},
		"A-A/1": {Cells: []Cell{cell("A-A", "INCONCLUSIVE"), cell("B-B", "PASS"), cell("A-B", "FAIL")}},
	} {
		transition, run := s.Failure()
		index := 0
		if run != nil {
			index = run.Index
		}
		if got := fmt.Sprintf("%s/%d", transition, index); got != want {
			t.Errorf("Failure = %s, esperado %s", got, want)
		}
	}
}
