// Package api é o contrato HTTP do servidor. Os tipos de Python e de TypeScript são gerados daqui.
package api

import (
	"time"

	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// Limites aceitos pelo servidor.
const (
	MaxReport   = 32 << 20
	MaxEvidence = 100 << 20
)

// Overview resume um período.
type Overview struct {
	Days             int          `json:"days"`
	Releases         int          `json:"releases"`
	Projects         int          `json:"projects"`
	ScenariosPassed  int          `json:"scenariosPassed"`
	ScenariosTotal   int          `json:"scenariosTotal"`
	RegressionsFixed int          `json:"regressionsFixed"`
	RegressionsOpen  []Regression `json:"regressionsOpen"`
}

// Regression é uma jornada que quebrou na troca de versão e ainda não voltou a passar na mesma branch.
type Regression struct {
	Project   string    `json:"project"`
	Branch    string    `json:"branch"`
	Scenario  string    `json:"scenario"`
	ReleaseID string    `json:"releaseId"`
	Since     time.Time `json:"since"`
}

// Project é uma aplicação e o que se sabe dela.
type Project struct {
	Name     string   `json:"name"`
	OnAir    []OnAir  `json:"onAir"`            // versões em uso no período, da mais antiga à atual
	Latest   *Release `json:"latest,omitempty"` // última análise
	Runnable bool     `json:"runnable"`         // o servidor pode executar os testes deste projeto
}

// OnAir é a versão que passou a ser a referência A em um momento.
type OnAir struct {
	Label string    `json:"label"`
	ID    string    `json:"id"`
	Since time.Time `json:"since"`
}

// Release é o resumo de uma análise: a troca de A para B em um projeto.
type Release struct {
	ID              string         `json:"id"`
	Project         string         `json:"project"`
	Verdict         verdict.Status `json:"verdict"`
	Approved        bool           `json:"approved"`
	Partial         bool           `json:"partial"`
	Note            string         `json:"note"` // o que quebrou, em uma linha
	A               report.Version `json:"a"`
	B               report.Version `json:"b"`
	ScenariosPassed int            `json:"scenariosPassed"`
	ScenariosTotal  int            `json:"scenariosTotal"`
	Context         report.Context `json:"context"`
	StartedAt       time.Time      `json:"startedAt"`
	DurationMs      int64          `json:"durationMs"`
	ReceivedAt      time.Time      `json:"receivedAt"`
}

// ReleaseDetail traz o relatório completo.
type ReleaseDetail struct {
	Release
	Report report.Report `json:"report"`
}

// Received responde ao envio de um relatório.
type Received struct {
	Release         Release  `json:"release"`
	MissingEvidence []string `json:"missingEvidence"` // arquivos citados no relatório que ainda não chegaram
}

// RunRequest pede uma execução na máquina do servidor. O que roda é o releaselab.yml declarado por quem o opera.
type RunRequest struct {
	Project  string `json:"project"`
	A        string `json:"a,omitempty"`
	B        string `json:"b,omitempty"`
	Profile  string `json:"profile,omitempty"`
	Scenario string `json:"scenario,omitempty"`
}

// RunStatus é o estado de uma execução.
type RunStatus string

const (
	RunQueued   RunStatus = "queued"
	RunRunning  RunStatus = "running"
	RunDone     RunStatus = "done"
	RunFailed   RunStatus = "failed" // não foi possível testar; não é uma reprovação da aplicação
	RunCanceled RunStatus = "canceled"
)

// Run é uma execução pedida ao servidor.
type Run struct {
	RunRequest
	ID         string     `json:"id"`
	Status     RunStatus  `json:"status"`
	Error      string     `json:"error,omitempty"`
	ReleaseID  string     `json:"releaseId,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Gate diz se uma candidata pode ser publicada.
type Gate struct {
	Project   string         `json:"project"`
	Candidate string         `json:"candidate"`
	Approved  bool           `json:"approved"`
	Verdict   verdict.Status `json:"verdict"`
	Baseline  string         `json:"baseline"` // versão A com que a candidata foi comparada
	ReleaseID string         `json:"releaseId"`
	Reason    string         `json:"reason"`
}

// Started avisa que um teste começou, para o check do pull request mostrar isso.
type Started struct {
	Context   report.Context `json:"context"`
	StartedAt time.Time      `json:"startedAt"`
}

// Error é o corpo de toda resposta de erro.
type Error struct {
	Message string `json:"error"`
}
