package mcpserver

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

const (
	maxEvents = 60
	maxTail   = 4 << 10
)

// evidence é o que basta para investigar sem abrir o relatório, em linhas curtas.
type evidence struct {
	Scenario   string         `json:"scenario"`
	Test       string         `json:"test"`
	Verdict    verdict.Status `json:"verdict"`
	Reason     string         `json:"reason"`
	Transition string         `json:"transition,omitempty" jsonschema:"a execução descrita nos campos abaixo"`
	Error      string         `json:"error,omitempty"`
	Divergence string         `json:"divergence,omitempty" jsonschema:"primeiro ponto em que a troca difere dos controles; é uma pista, não a causa"`
	Timeline   []string       `json:"timeline,omitempty" jsonschema:"horário, versão que atendeu e o que aconteceu"`
	Controls   []string       `json:"controls,omitempty" jsonschema:"a mesma requisição quando a versão não muda"`
	Logs       []logTail      `json:"logs,omitempty"`
	Files      []file         `json:"files,omitempty" jsonschema:"arquivos nesta máquina, para uma pessoa abrir"`
}

type logTail struct {
	Name string `json:"name"`
	Tail string `json:"tail"`
}

type file struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (s *server) evidence(_ context.Context, _ *mcp.CallToolRequest, in choice) (*mcp.CallToolResult, evidence, error) {
	x, dir, err := s.choose(in)
	if err != nil {
		return nil, evidence{}, err
	}
	out := evidence{Scenario: x.ID, Test: x.Test, Verdict: x.Verdict, Reason: x.Reason}
	transition, run := x.Failure()
	if run == nil {
		return nil, out, nil
	}
	out.Transition, out.Error, out.Timeline = transition, run.Error, lines(run.Timeline)
	if x.Divergence != nil && transition == verdict.Transition {
		out.Divergence = describe(x.Divergence.Event)
		out.Controls = controls(x, x.Divergence.Event)
	}
	for _, e := range run.Evidence {
		path := filepath.Join(dir, filepath.FromSlash(e.Path))
		if e.Kind == "log" {
			if t := tail(path); t != "" {
				out.Logs = append(out.Logs, logTail{e.Name, t})
			}
			continue
		}
		out.Files = append(out.Files, file{e.Name, path})
	}
	return nil, out, nil
}

// lines resume a linha do tempo. O que vem depois da troca interessa mais do que o carregamento da página.
func lines(events []timeline.Event) (out []string) {
	skip := 0
	if len(events) > maxEvents {
		skip = len(events) - maxEvents
		for i, e := range events {
			if e.Kind == timeline.KindSwitch {
				skip = min(skip, max(0, i-maxEvents/4))
			}
		}
		out = append(out, fmt.Sprintf("(%d eventos ao todo; os primeiros %d ficaram de fora)", len(events), skip))
	}
	for i, e := range events[skip:] {
		if i == maxEvents {
			return append(out, "(o restante está no relatório)")
		}
		out = append(out, fmt.Sprintf("%.2fs %s", float64(e.OffsetMs)/1000, describe(e)))
	}
	return out
}

func describe(e timeline.Event) string {
	s := report.Describe(e)
	if e.Kind == timeline.KindRequest {
		s = "[" + e.Version + "] " + s
	}
	if e.RequestBody != "" {
		s += " | enviado: " + e.RequestBody
	}
	if e.ResponseBody != "" {
		s += " | recebido: " + e.ResponseBody
	}
	return s
}

// controls procura, nas execuções sem troca, a mesma requisição da divergência.
func controls(x *report.Scenario, e timeline.Event) (out []string) {
	if e.Kind != timeline.KindRequest {
		return nil
	}
	for _, c := range x.Cells {
		if c.Transition == verdict.Transition || len(c.Runs) == 0 {
			continue
		}
		found := "não acontece"
		for _, other := range c.Runs[0].Timeline {
			if other.AfterSwitch && other.Method == e.Method && other.Path == e.Path {
				found = describe(other)
				break
			}
		}
		out = append(out, c.Transition+": "+found)
	}
	return out
}

// tail lê o fim de um registro, começando em uma linha inteira.
func tail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	cut := false
	if info, err := f.Stat(); err == nil && info.Size() > maxTail {
		_, err := f.Seek(-maxTail, io.SeekEnd)
		cut = err == nil
	}
	raw, _ := io.ReadAll(f)
	text := string(raw)
	if cut {
		_, text, _ = strings.Cut(text, "\n")
	}
	return strings.TrimSpace(strings.ToValidUTF8(text, ""))
}
