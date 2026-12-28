// Package report define o contrato do relatório e gera os formatos de saída.
package report

import (
	"time"

	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// SchemaVersion muda quando um campo é removido ou muda de significado.
const SchemaVersion = 1

// Report é o conteúdo de report.json.
type Report struct {
	SchemaVersion int                `json:"schemaVersion"`
	Tool          string             `json:"tool"`
	Project       string             `json:"project"`
	Profile       string             `json:"profile,omitempty"`
	Partial       bool               `json:"partial,omitempty"` // só parte dos cenários ou das transições foi executada
	Context       Context            `json:"context,omitzero"`
	StartedAt     time.Time          `json:"startedAt"`
	DurationMs    int64              `json:"durationMs"`
	Verdict       verdict.Status     `json:"verdict"`
	Approved      bool               `json:"approved"`        // a política permite publicar
	Allow         []string           `json:"allow,omitempty"` // vereditos tolerados pela política
	Versions      map[string]Version `json:"versions"`
	Scenarios     []Scenario         `json:"scenarios"`
}

// Conclude calcula todos os vereditos a partir das execuções, aplica a política e devolve o código de saída.
func (r *Report) Conclude() int {
	var all []verdict.Status
	var results []verdict.Result
	for i := range r.Scenarios {
		s := &r.Scenarios[i]
		cells := map[string]verdict.Status{}
		for j := range s.Cells {
			c := &s.Cells[j]
			var runs []verdict.Status
			for _, run := range c.Runs {
				runs = append(runs, run.Status)
			}
			c.Status = verdict.Cell(runs)
			cells[c.Transition] = c.Status
		}
		s.Verdict, s.Reason = verdict.Scenario(cells)
		all = append(all, s.Verdict)
		results = append(results, verdict.Result{Status: s.Verdict, Critical: s.Critical})
	}
	r.Verdict = verdict.Overall(all)
	code := verdict.Decide(results, r.Allow)
	r.Approved = code == verdict.ExitPass
	return code
}

// Context diz o que estava em teste e de onde veio a execução. Só o CI preenche tudo.
type Context struct {
	Repository  string `json:"repository,omitempty"` // dono/nome no GitHub
	Branch      string `json:"branch,omitempty"`     // branch ou tag da candidata
	Commit      string `json:"commit,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
	RunURL      string `json:"runUrl,omitempty"`
}

// Version identifica exatamente o que foi testado.
type Version struct {
	Label  string `json:"label"`            // nome curto: a tag, a branch ou o que a pessoa escolheu
	Source string `json:"source"`           // git, image, url ou path
	Ref    string `json:"ref"`              // o que foi pedido
	ID     string `json:"id,omitempty"`     // SHA do commit ou digest da imagem
	Pinned string `json:"pinned,omitempty"` // imagem com o digest, para baixar exatamente a mesma
	Notice string `json:"notice,omitempty"` // como a ref foi resolvida
}

// Scenario é uma jornada e suas transições.
type Scenario struct {
	ID         string         `json:"id"`
	Test       string         `json:"test"`
	Critical   bool           `json:"critical"` // pode reprovar a entrega
	Verdict    verdict.Status `json:"verdict"`
	Reason     string         `json:"reason"`
	Divergence *Divergence    `json:"divergence,omitempty"`
	Reproduce  string         `json:"reproduce"`
	Cells      []Cell         `json:"cells"`
}

// Divergence é o primeiro ponto observável em que a transição difere dos controles.
type Divergence struct {
	Run   int            `json:"run"`
	Event timeline.Event `json:"event"`
}

// Cell é uma transição com todas as repetições.
type Cell struct {
	Transition string         `json:"transition"`
	Status     verdict.Status `json:"status"`
	Runs       []Run          `json:"runs"`
}

// Run é uma execução isolada.
type Run struct {
	Index      int              `json:"index"`
	Status     verdict.Status   `json:"status"`
	DurationMs int64            `json:"durationMs"`
	Error      string           `json:"error,omitempty"`
	Warnings   []string         `json:"warnings,omitempty"`
	Timeline   []timeline.Event `json:"timeline"`
	Evidence   []Evidence       `json:"evidence"`
}

// Evidence é um arquivo, com caminho relativo à pasta do relatório.
type Evidence struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"` // image, trace, video, log ou file
}
