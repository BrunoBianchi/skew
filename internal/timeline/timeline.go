// Package timeline registra, em ordem, o que aconteceu em uma execução.
package timeline

import (
	"sync"
	"time"
)

const (
	KindBegin         = "begin"
	KindSwitch        = "switch"
	KindRequest       = "request"
	KindConsole       = "console"
	KindPageError     = "pageerror"
	KindRequestFailed = "requestfailed"
	KindProbe         = "probe"
)

// Event é um fato observado. Todos os textos já chegam mascarados.
type Event struct {
	OffsetMs     int64  `json:"offsetMs"`
	Kind         string `json:"kind"`
	AfterSwitch  bool   `json:"afterSwitch"`
	Version      string `json:"version,omitempty"`
	Method       string `json:"method,omitempty"`
	Path         string `json:"path,omitempty"`
	Status       int    `json:"status,omitempty"`
	Resource     string `json:"resource,omitempty"`
	ContentType  string `json:"contentType,omitempty"`
	DurationMs   int64  `json:"durationMs,omitempty"`
	RequestBody  string `json:"requestBody,omitempty"`
	ResponseBody string `json:"responseBody,omitempty"`
	Message      string `json:"message,omitempty"`
	Anomaly      string `json:"anomaly,omitempty"`
}

// signature identifica eventos equivalentes em execuções diferentes.
type signature struct {
	kind, method, path, message, anomaly string
}

func (e Event) signature() signature {
	return signature{e.Kind, e.Method, e.Path, e.Message, e.Anomaly}
}

// Timeline acumula eventos de forma segura entre goroutines.
type Timeline struct {
	mu       sync.Mutex
	start    time.Time
	switched bool
	events   []*Event
}

// New inicia a contagem de tempo.
func New() *Timeline { return &Timeline{start: time.Now()} }

// Add acrescenta um evento e devolve um identificador para completá-lo depois.
// Uma requisição entra na linha do tempo quando chega, não quando termina.
func (t *Timeline) Add(e Event) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.add(e)
}

func (t *Timeline) add(e Event) int {
	e.OffsetMs = time.Since(t.start).Milliseconds()
	e.AfterSwitch = t.switched
	t.events = append(t.events, &e)
	return len(t.events) - 1
}

// Update altera um evento já registrado.
func (t *Timeline) Update(id int, f func(*Event)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f(t.events[id])
}

// MarkSwitch registra o checkpoint; tudo que vier depois fica marcado como posterior à troca.
func (t *Timeline) MarkSwitch(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e.Kind = KindSwitch
	t.add(e)
	t.switched = true
}

// Snapshot copia os eventos.
func (t *Timeline) Snapshot() []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Event, len(t.events))
	for i, e := range t.events {
		out[i] = *e
	}
	return out
}

// FirstDivergence devolve o primeiro evento anômalo depois da troca que não aparece nos controles.
func FirstDivergence(run []Event, controls [][]Event) *Event {
	known := map[signature]bool{}
	for _, c := range controls {
		for _, e := range c {
			if e.Anomaly != "" {
				known[e.signature()] = true
			}
		}
	}
	for _, e := range run {
		if e.AfterSwitch && e.Anomaly != "" && !known[e.signature()] {
			return &e
		}
	}
	return nil
}
