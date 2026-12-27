package report

import (
	"embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// EvidenceDir guarda traces, screenshots e logs dentro da pasta do relatório.
const EvidenceDir = "evidence"

// File é o relatório que as outras partes leem.
const File = "report.json"

var generated = []string{File, "report.html", "junit.xml", "summary.md", EvidenceDir}

// Prepare limpa um relatório anterior. Uma pasta com outro conteúdo não é tocada.
func Prepare(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		known := false
		for _, g := range generated {
			known = known || e.Name() == g
		}
		if !known {
			return fmt.Errorf("%s contém %s, que não é de um relatório; escolha outra pasta com --out", dir, e.Name())
		}
	}
	for _, g := range generated {
		if err := os.RemoveAll(filepath.Join(dir, g)); err != nil {
			return err
		}
	}
	return nil
}

// Write grava todos os formatos em dir.
func Write(dir string, r *Report) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	html, err := HTML(r)
	if err != nil {
		return err
	}
	junit, err := JUnit(r)
	if err != nil {
		return err
	}
	for name, content := range map[string][]byte{
		File: raw, "report.html": html, "junit.xml": junit, "summary.md": []byte(Markdown(r)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

var labels = map[verdict.Status]string{
	verdict.Pass:                 "Passou",
	verdict.Fail:                 "Falhou",
	verdict.TransitionRegression: "Regressão de transição",
	verdict.Inconclusive:         "Inconclusivo",
	verdict.Flaky:                "Instável",
}

// Describe resume um evento em uma linha.
func Describe(e timeline.Event) string {
	if e.Kind != timeline.KindRequest {
		if e.Anomaly != "" {
			return e.Anomaly + ": " + e.Message
		}
		return e.Message
	}
	s := e.Method + " " + e.Path
	if e.Status != 0 {
		s += fmt.Sprintf(" → HTTP %d", e.Status)
	}
	if e.Anomaly != "" && !strings.HasPrefix(e.Anomaly, "HTTP ") {
		s += " (" + e.Anomaly + ")"
	}
	return s
}

//go:embed report.html.tmpl
var assets embed.FS

var page = template.Must(template.New("report.html.tmpl").Funcs(template.FuncMap{
	"label":    func(s verdict.Status) string { return labels[s] },
	"describe": Describe,
	"offset":   func(ms int64) string { return fmt.Sprintf("%.2fs", float64(ms)/1000) },
	"seconds":  func(ms int64) string { return fmt.Sprintf("%.1fs", float64(ms)/1000) },
	"short":    shortID,
	"playwright": func(test string) string {
		if file, _, _ := strings.Cut(test, "::"); strings.HasSuffix(file, ".py") {
			return "playwright"
		}
		return "npx playwright"
	},
	"images": func(ev []Evidence) []Evidence { return filter(ev, true) },
	"files":  func(ev []Evidence) []Evidence { return filter(ev, false) },
}).ParseFS(assets, "report.html.tmpl"))

func filter(ev []Evidence, images bool) (out []Evidence) {
	for _, e := range ev {
		if (e.Kind == "image") == images {
			out = append(out, e)
		}
	}
	return out
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// HTML gera a página do relatório.
func HTML(r *Report) ([]byte, error) {
	var b strings.Builder
	err := page.Execute(&b, r)
	return []byte(b.String()), err
}

// Markdown gera o resumo usado no GitHub. Corpos de requisição ficam de fora: no pull request, quem lê o
// repositório lê o resumo.
func Markdown(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## ReleaseLab: %s\n\n", labels[r.Verdict])
	fmt.Fprintf(&b, "**Projeto:** %s  \n", cell(r.Project))
	for _, name := range []string{"A", "B"} {
		if v, ok := r.Versions[name]; ok {
			fmt.Fprintf(&b, "**Versão %s:** %s", name, cell(v.Label))
			if v.ID != "" {
				fmt.Fprintf(&b, " (`%s`)", shortID(v.ID))
			}
			b.WriteString("  \n")
		}
	}
	if r.Approved && r.Verdict != verdict.Pass {
		b.WriteString("\nAprovado pela política do projeto: o problema abaixo não bloqueia a entrega.\n")
	}
	if r.Partial {
		b.WriteString("\nExecução parcial: nem todos os cenários e transições rodaram.\n")
	}
	b.WriteString("\n| Cenário | A→A | B→B | A→B | Veredito |\n|---|---|---|---|---|\n")
	for _, s := range r.Scenarios {
		cells := map[string]string{}
		for _, c := range s.Cells {
			cells[c.Transition] = labels[c.Status]
		}
		fmt.Fprintf(&b, "| %s |", cell(s.ID))
		for _, t := range verdict.Transitions {
			if cells[t] == "" {
				cells[t] = "não executado"
			}
			fmt.Fprintf(&b, " %s |", cells[t])
		}
		note := ""
		if !s.Critical {
			note = " (não bloqueia)"
		}
		fmt.Fprintf(&b, " **%s**%s |\n", labels[s.Verdict], note)
	}
	for _, s := range r.Scenarios {
		var notes []string
		for _, c := range s.Cells {
			for _, run := range c.Runs {
				for _, w := range run.Warnings {
					notes = append(notes, fmt.Sprintf("%s nº %d: %s", c.Transition, run.Index, w))
				}
			}
		}
		if s.Verdict == verdict.Pass && len(notes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n### %s\n\n%s\n", cell(s.ID), s.Reason)
		for _, n := range notes {
			fmt.Fprintf(&b, "\n- Aviso: %s", n)
		}
		if len(notes) > 0 {
			b.WriteString("\n")
		}
		if d := s.Divergence; d != nil {
			fmt.Fprintf(&b, "\n**Primeira divergência observada** (%s depois do início; correlação, não causa comprovada):\n\n%s",
				fmt.Sprintf("%.2fs", float64(d.Event.OffsetMs)/1000), fence(Describe(d.Event)))
		}
		if s.Verdict != verdict.Pass {
			if msg := firstError(s); msg != "" {
				b.WriteString("\n<details><summary>Erro do teste</summary>\n\n" + fence(msg) + "\n</details>\n")
			}
			b.WriteString("\n**Reproduzir:**\n\n" + fence(s.Reproduce))
		}
	}
	return b.String()
}

// firstError prefere o erro da transição, que é o que explica o veredito.
func firstError(s Scenario) string {
	for i := len(s.Cells) - 1; i >= 0; i-- {
		for _, run := range s.Cells[i].Runs {
			if run.Error != "" {
				return run.Error
			}
		}
	}
	return ""
}

// fence usa uma cerca maior que qualquer sequência de crases do conteúdo.
func fence(s string) string {
	ticks := "```"
	for strings.Contains(s, ticks) {
		ticks += "`"
	}
	return ticks + "text\n" + strings.TrimSpace(s) + "\n" + ticks + "\n"
}

func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "<", "&lt;", "`", "'", "@", "@\u200b").Replace(s)
}

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Errors   int         `xml:"errors,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name    string        `xml:"name,attr"`
	Class   string        `xml:"classname,attr"`
	Time    string        `xml:"time,attr"`
	Failure *junitMessage `xml:"failure,omitempty"`
	Error   *junitMessage `xml:"error,omitempty"`
}

type junitMessage struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// JUnit gera um caso por cenário; as células ficam na mensagem.
func JUnit(r *Report) ([]byte, error) {
	out := junitSuites{Name: "releaselab"}
	suite := junitSuite{Name: r.Project}
	for _, s := range r.Scenarios {
		var ms int64
		for _, c := range s.Cells {
			for _, run := range c.Runs {
				ms += run.DurationMs
			}
		}
		tc := junitCase{Name: s.ID, Class: r.Project, Time: fmt.Sprintf("%.3f", float64(ms)/1000)}
		msg := &junitMessage{Message: string(s.Verdict) + ": " + s.Reason, Text: firstError(s)}
		switch s.Verdict {
		case verdict.Pass:
		case verdict.Inconclusive:
			tc.Error = msg
			suite.Errors++
		default:
			tc.Failure = msg
			suite.Failures++
		}
		suite.Tests++
		suite.Cases = append(suite.Cases, tc)
	}
	out.Tests, out.Failures, out.Errors, out.Suites = suite.Tests, suite.Failures, suite.Errors, []junitSuite{suite}
	raw, err := xml.MarshalIndent(out, "", "  ")
	return append([]byte(xml.Header), raw...), err
}
