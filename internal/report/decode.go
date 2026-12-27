package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BrunoBianchi/skew/internal/verdict"
)

// Decode lê um relatório que veio de fora. Os vereditos são recalculados a partir das execuções: um
// relatório que se diz aprovado e não confere é recusado.
func Decode(raw []byte) (*Report, error) {
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("o relatório não é um JSON válido: %w", err)
	}
	if r.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("versão %d do relatório não é suportada; esta aceita a %d", r.SchemaVersion, SchemaVersion)
	}
	if r.Project == "" || r.StartedAt.IsZero() || len(r.Scenarios) == 0 {
		return nil, errors.New("o relatório não tem projeto, horário ou cenários")
	}
	if len(r.Versions) == 0 {
		return nil, errors.New("o relatório não diz quais versões foram testadas")
	}
	for name := range r.Versions {
		if name != "A" && name != "B" {
			return nil, fmt.Errorf("versão desconhecida: %q", name)
		}
	}
	files := map[string]bool{}
	seen := map[string]bool{}
	for _, s := range r.Scenarios {
		if s.ID == "" || strings.Contains(s.ID, "\x00") || seen[s.ID] {
			return nil, fmt.Errorf("cenário com id vazio, inválido ou repetido: %q", s.ID)
		}
		seen[s.ID] = true
		var transitions []string
		for _, c := range s.Cells {
			if !slices.Contains(verdict.Transitions, c.Transition) || slices.Contains(transitions, c.Transition) {
				return nil, fmt.Errorf("cenário %s: transição inválida ou repetida: %q", s.ID, c.Transition)
			}
			transitions = append(transitions, c.Transition)
			for _, run := range c.Runs {
				if !slices.Contains([]verdict.Status{verdict.Pass, verdict.Fail, verdict.Inconclusive}, run.Status) {
					return nil, fmt.Errorf("cenário %s: estado inválido: %q", s.ID, run.Status)
				}
				for _, e := range run.Evidence {
					if files[e.Path] || !evidencePath(e.Path) {
						return nil, fmt.Errorf("cenário %s: caminho de evidência inválido ou repetido: %q", s.ID, e.Path)
					}
					files[e.Path] = true
				}
			}
		}
	}
	claimed, approved := r.Verdict, r.Approved
	r.Conclude()
	if r.Verdict != claimed || r.Approved != approved {
		return nil, fmt.Errorf("o veredito não confere com as execuções: o relatório diz %s, as execuções dão %s", claimed, r.Verdict)
	}
	return &r, nil
}

// evidencePath aceita só arquivos dentro da pasta de evidências, com o caminho já normalizado.
func evidencePath(p string) bool {
	return strings.HasPrefix(p, EvidenceDir+"/") && path.Clean(p) == p && filepath.IsLocal(p) && !strings.ContainsAny(p, "\x00\\")
}

// Files lista os arquivos citados no relatório.
func (r *Report) Files() (out []Evidence) {
	for _, s := range r.Scenarios {
		for _, c := range s.Cells {
			for _, run := range c.Runs {
				out = append(out, run.Evidence...)
			}
		}
	}
	return out
}

// WithoutEvidence devolve uma cópia sem referência a screenshots, traces e logs.
func (r *Report) WithoutEvidence() *Report {
	out := *r
	out.Scenarios = slices.Clone(r.Scenarios)
	for i := range out.Scenarios {
		s := &out.Scenarios[i]
		s.Cells = slices.Clone(s.Cells)
		for j := range s.Cells {
			c := &s.Cells[j]
			c.Runs = slices.Clone(c.Runs)
			for k := range c.Runs {
				c.Runs[k].Evidence = nil
			}
		}
	}
	return &out
}

// Note resume em uma linha o que decidiu o veredito.
func (r *Report) Note() string {
	for _, s := range r.Scenarios {
		if s.Verdict != r.Verdict || s.Verdict == verdict.Pass {
			continue
		}
		if s.Divergence != nil {
			return s.ID + ": " + Describe(s.Divergence.Event)
		}
		return s.ID + ": " + s.Reason
	}
	return ""
}

// Passed conta os cenários que passaram.
func (r *Report) Passed() (n int) {
	for _, s := range r.Scenarios {
		if s.Verdict == verdict.Pass {
			n++
		}
	}
	return n
}
