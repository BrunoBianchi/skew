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
	StartedAt     time.Time          `json:"startedAt"`
	DurationMs    int64              `json:"durationMs"`
	Verdict       verdict.Status     `json:"verdict"`
	Versions      map[string]Version `json:"versions"`
	Scenarios     []Scenario         `json:"scenarios"`
}

// Version identifica exatamente o que foi testado.
type Version struct {
	Source string `json:"source"`           // git, image, url ou path
	Ref    string `json:"ref"`              // o que foi pedido
	ID     string `json:"id,omitempty"`     // SHA do commit ou ID da imagem
	Notice string `json:"notice,omitempty"` // como a ref foi resolvida
}

// Scenario é uma jornada e suas transições.
type Scenario struct {
	ID         string         `json:"id"`
	Test       string         `json:"test"`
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
